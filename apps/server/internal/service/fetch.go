package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"golang.org/x/sync/errgroup"

	"git.kwkaiser.io/kwkaiser/housing/internal/apify"
	"git.kwkaiser.io/kwkaiser/housing/internal/geo"
	"git.kwkaiser.io/kwkaiser/housing/internal/listing"
	"git.kwkaiser.io/kwkaiser/housing/internal/listing/dedupe"
	"git.kwkaiser.io/kwkaiser/housing/internal/media"
	"git.kwkaiser.io/kwkaiser/housing/internal/profile"
	"git.kwkaiser.io/kwkaiser/housing/internal/providers/craigslist"
	"git.kwkaiser.io/kwkaiser/housing/internal/providers/facebook"
	"git.kwkaiser.io/kwkaiser/housing/internal/providers/redfin"
	"git.kwkaiser.io/kwkaiser/housing/internal/providers/streeteasy"
	"git.kwkaiser.io/kwkaiser/housing/internal/providers/zillow"
	"git.kwkaiser.io/kwkaiser/housing/internal/store"
	"git.kwkaiser.io/kwkaiser/housing/internal/telemetry"
)

const DefaultMaxChargeUSD = 1.0

type FetchOptions struct {
	Collection       string
	Sources          []listing.Source
	Mode             profile.Mode
	Search           profile.Search
	Enrich           bool
	Photos           bool
	MaxChargeUSD     float64
	ApifyConcurrency int
}

type FetchResult struct {
	Day        string
	Listings   []listing.Listing
	Observed   int
	Distinct   int
	Duplicates int
	SourceErrs []SourceError
}

type SourceError struct {
	Source listing.Source
	Err    error
}

func (e SourceError) Error() string { return string(e.Source) + ": " + e.Err.Error() }

func (e SourceError) Unwrap() error { return e.Err }

func (s *Service) Fetch(ctx context.Context, o FetchOptions, log *slog.Logger) (res FetchResult, err error) {
	ctx, span := telemetry.Start(ctx, "service.Fetch", attribute.String("collection", o.Collection))
	defer func() { telemetry.End(span, err) }()
	log = s.logger(log)
	flog := log.With("stage", StageFetch)
	if o.Search.Location == "" && slices.ContainsFunc(o.Sources, func(src listing.Source) bool { return !o.Search.UsesRegions(src) }) {
		return res, fmt.Errorf("a location is required for sources searched by radius")
	}
	if o.Search.Limit <= 0 {
		return res, fmt.Errorf("the search limit must be positive")
	}
	if len(o.Sources) == 0 {
		return res, fmt.Errorf("at least one source is required")
	}
	q := o.Search.Query(o.Mode)
	res.Day = store.Day(s.cfg.Now())

	token, err := s.cfg.Keys.Apify()
	if err != nil {
		return res, err
	}
	runner := apify.Limit(s.cfg.Clients.Apify(token, o.MaxChargeUSD), cmpOr(o.ApifyConcurrency, apify.DefaultConcurrency))

	providers := make([]listing.Provider, len(o.Sources))
	for i, source := range o.Sources {
		p, err := s.cfg.Clients.Provider(source, runner)
		if err != nil {
			return res, err
		}
		levels := GroupBySupport(q.Amenities, listing.CapabilitiesOf(p, q.Offer))
		if as := levels[listing.SupportEnrich]; len(as) > 0 {
			if !o.Enrich {
				return res, fmt.Errorf("%s can only check %s for %s listings on listing details; enable enrichment to filter on them", source, joinAmenities(as), o.Mode)
			}
			flog.InfoContext(ctx, "amenities checked after enrichment", "source", source, "amenities", joinAmenities(as))
		}
		if as := levels[listing.SupportResults]; len(as) > 0 {
			flog.InfoContext(ctx, "amenities checked against search results", "source", source, "amenities", joinAmenities(as))
		}
		if as := levels[""]; len(as) > 0 {
			flog.WarnContext(ctx, "source cannot report amenities; none of its listings will match", "source", source, "amenities", joinAmenities(as))
		}
		providers[i] = p
	}

	results := make([][]listing.Listing, len(providers))
	stages := make([]string, len(providers))
	failures := make([]error, len(providers))
	var g errgroup.Group
	for i, p := range providers {
		g.Go(func() error {
			ls, stage, err := s.fetchOne(ctx, p, q, o, flog.With("source", p.Source()))
			if err != nil {
				failures[i] = SourceError{Source: p.Source(), Err: err}
				return nil
			}
			results[i], stages[i] = ls, stage
			return nil
		})
	}
	g.Wait()
	if err := ctx.Err(); err != nil {
		return res, err
	}
	for _, err := range failures {
		if se, ok := err.(SourceError); ok {
			res.SourceErrs = append(res.SourceErrs, se)
		}
	}
	if len(res.SourceErrs) == len(providers) {
		return res, errors.Join(failures...)
	}
	for _, se := range res.SourceErrs {
		flog.WarnContext(ctx, "source failed; continuing without it", "source", se.Source, "err", se.Err)
	}
	stored, err := s.loadStored(ctx, slices.Concat(results...))
	if err != nil {
		return res, err
	}
	ShareAmenities(q.Offer, stored, results)
	for i, ls := range results {
		if failures[i] != nil {
			continue
		}
		total := len(ls)
		results[i] = slices.DeleteFunc(ls, func(l listing.Listing) bool { return !q.Matches(l) })
		flog.InfoContext(ctx, "filtered", "source", providers[i].Source(), "after", stages[i], "matching", len(results[i]), "total", total)
	}
	listings := CarryOver(stored, slices.Concat(results...))
	s.locate(ctx, listings, flog)
	if len(o.Search.Areas) > 0 {
		total := len(listings)
		listings = slices.DeleteFunc(listings, func(l listing.Listing) bool {
			return !geo.Placed(l) || !o.Search.Contains(*l.Coordinates)
		})
		flog.InfoContext(ctx, "filtered to search areas", "matching", len(listings), "total", total)
	}

	if err := s.observe(ctx, res.Day, o.Collection, listings); err != nil {
		return res, err
	}
	res.Observed = len(listings)
	flog.InfoContext(ctx, "stored observations", "listings", len(listings), "day", res.Day)

	distinct := dedupeFresh(ctx, stored, listings)
	for _, g := range distinct {
		res.Duplicates += len(g.Others)
	}
	res.Distinct = len(distinct)
	if res.Duplicates > 0 {
		log.InfoContext(ctx, "deduplicated", "stage", StageDedupe, "distinct", res.Distinct, "duplicates", res.Duplicates)
	}
	listings = dedupe.Primaries(distinct)

	if o.Photos && len(listings) > 0 {
		p := media.NewProcessor(s.photoFetcher(), s.images(), media.NewGrid())
		p.Logger = log.With("stage", StagePhotos)
		if err := p.FetchPhotos(ctx, listings); err != nil {
			return res, err
		}
		log.InfoContext(ctx, "photos downloaded", "stage", StagePhotos)
	}
	res.Listings = listings
	return res, nil
}

func (s *Service) loadStored(ctx context.Context, fresh []listing.Listing) (stored []listing.Listing, err error) {
	ctx, span := telemetry.Start(ctx, "service.loadStored", attribute.Int("fresh", len(fresh)))
	defer func() { telemetry.End(span, err) }()
	stored, err = s.db.Load(ctx)
	span.SetAttributes(attribute.Int("stored", len(stored)))
	return stored, err
}

func (s *Service) observe(ctx context.Context, day, collection string, listings []listing.Listing) (err error) {
	ctx, span := telemetry.Start(ctx, "service.observe", attribute.Int("listings", len(listings)))
	defer func() { telemetry.End(span, err) }()
	return s.db.Observe(ctx, day, collection, listings)
}

func dedupeFresh(ctx context.Context, stored, fresh []listing.Listing) []dedupe.Group {
	_, span := telemetry.Start(ctx, "service.dedupe", attribute.Int("stored", len(stored)), attribute.Int("fresh", len(fresh)))
	defer span.End()
	groups := FreshGroups(stored, fresh)
	span.SetAttributes(attribute.Int("distinct", len(groups)))
	return groups
}

func FreshGroups(stored, fresh []listing.Listing) []dedupe.Group {
	isFresh := make(map[string]bool, len(fresh))
	for _, l := range fresh {
		isFresh[dedupe.Key(l)] = true
	}
	all := slices.DeleteFunc(slices.Clone(stored), func(l listing.Listing) bool { return isFresh[dedupe.Key(l)] })
	all = append(all, fresh...)

	var out []dedupe.Group
	for _, g := range dedupe.Groups(all) {
		if slices.ContainsFunc(g.Members(), func(l listing.Listing) bool { return isFresh[dedupe.Key(l)] }) {
			out = append(out, g)
		}
	}
	return out
}

func CarryOver(stored, fresh []listing.Listing) []listing.Listing {
	byKey := make(map[string]listing.Listing, len(stored))
	for _, l := range stored {
		byKey[string(l.Source)+"/"+l.SourceID] = l
	}
	out := make([]listing.Listing, len(fresh))
	for i, l := range fresh {
		if prev, ok := byKey[string(l.Source)+"/"+l.SourceID]; ok {
			if l.Assessments == nil {
				l.Assessments = prev.Assessments
			}
			if l.Collages == nil {
				l.Collages = prev.Collages
			}
			if !geo.Placed(l) && geo.Placed(prev) && l.Address == prev.Address {
				l.Coordinates = prev.Coordinates
			}
		}
		out[i] = l
	}
	return out
}

func (s *Service) fetchOne(ctx context.Context, p listing.Provider, q listing.Query, o FetchOptions, log *slog.Logger) (_ []listing.Listing, stage string, err error) {
	ctx, span := telemetry.Start(ctx, "service.fetchOne", attribute.String("source", string(p.Source())))
	defer func() { telemetry.End(span, err) }()
	sourceQuery := q
	sourceQuery.Amenities, _ = SplitAmenities(q.Amenities, p.Capabilities(q.Offer).Searchable())
	if ids := o.Search.Regions[p.Source()]; len(ids) > 0 {
		sourceQuery.Area = listing.Area{Regions: ids}
		log = log.With("regions", strings.Join(ids, ","))
	}

	listings, err := search(ctx, p, sourceQuery)
	if err != nil {
		return nil, "", err
	}
	log.InfoContext(ctx, "searched", "mode", o.Mode, "listings", len(listings))

	stage = "search"
	if enricher, ok := p.(listing.Enricher); ok && o.Enrich && len(listings) > 0 {
		if listings, err = enrich(ctx, p.Source(), enricher, listings); err != nil {
			return nil, "", err
		}
		stage = "enrich"
	}
	return listings, stage, nil
}

func ShareAmenities(offer listing.OfferType, stored []listing.Listing, fresh [][]listing.Listing) {
	type pos struct{ i, j int }
	at := map[string][]pos{}
	var pool []listing.Listing
	for i, ls := range fresh {
		for j, l := range ls {
			k := dedupe.Key(l)
			if _, seen := at[k]; !seen {
				pool = append(pool, l)
			}
			at[k] = append(at[k], pos{i, j})
		}
	}
	if len(pool) == 0 {
		return
	}
	for _, l := range stored {
		if _, ok := at[dedupe.Key(l)]; !ok && l.Offer == offer && len(l.Amenities) > 0 {
			pool = append(pool, l)
		}
	}
	for _, g := range dedupe.Groups(pool) {
		members := g.Members()
		if len(members) < 2 {
			continue
		}
		shared := map[listing.Amenity]bool{}
		for _, m := range members {
			for a, v := range m.Amenities {
				shared[a] = shared[a] || v
			}
		}
		for _, m := range members {
			for _, p := range at[dedupe.Key(m)] {
				l := &fresh[p.i][p.j]
				merged := maps.Clone(l.Amenities)
				if merged == nil {
					merged = map[listing.Amenity]bool{}
				}
				for a, v := range shared {
					if _, ok := merged[a]; !ok {
						merged[a] = v
					}
				}
				l.Amenities = merged
			}
		}
	}
}

func search(ctx context.Context, p listing.Provider, q listing.Query) (ls []listing.Listing, err error) {
	ctx, span := telemetry.Start(ctx, "provider.Search", attribute.String("source", string(p.Source())))
	defer func() {
		span.SetAttributes(attribute.Int("listings", len(ls)))
		telemetry.End(span, err)
	}()
	return p.Search(ctx, q)
}

func enrich(ctx context.Context, source listing.Source, e listing.Enricher, in []listing.Listing) (ls []listing.Listing, err error) {
	ctx, span := telemetry.Start(ctx, "provider.Enrich", attribute.String("source", string(source)), attribute.Int("input", len(in)))
	defer func() {
		span.SetAttributes(attribute.Int("listings", len(ls)))
		telemetry.End(span, err)
	}()
	return e.Enrich(ctx, in)
}

func NewProvider(source listing.Source, runner apify.Runner) (listing.Provider, error) {
	switch source {
	case listing.SourceZillow:
		return zillow.New(runner, zillow.NewAutocomplete()), nil
	case listing.SourceRedfin:
		return redfin.New(runner, zillow.NewAutocomplete()), nil
	case listing.SourceCraigslist:
		return craigslist.New(runner, zillow.NewAutocomplete()), nil
	case listing.SourceFacebook:
		return facebook.New(runner, zillow.NewAutocomplete()), nil
	case listing.SourceStreetEasy:
		return streeteasy.New(runner, zillow.NewAutocomplete()), nil
	}
	return nil, fmt.Errorf("unsupported source %q", source)
}

func ValidateSources(sources []listing.Source) error {
	for _, src := range sources {
		if _, err := NewProvider(src, nil); err != nil {
			return err
		}
	}
	return nil
}

func ValidateRegions(regions map[listing.Source][]string) error {
	var errs []error
	for _, src := range slices.Sorted(maps.Keys(regions)) {
		ids := regions[src]
		if len(ids) == 0 {
			continue
		}
		p, err := NewProvider(src, nil)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		rs, ok := p.(listing.RegionSearcher)
		if !ok {
			errs = append(errs, fmt.Errorf("%s cannot search by region", src))
			continue
		}
		known := rs.SearchRegions()
		for _, id := range ids {
			if !slices.ContainsFunc(known, func(r listing.Region) bool { return r.ID == id }) {
				errs = append(errs, fmt.Errorf("%s has no region %q", src, id))
			}
		}
	}
	return errors.Join(errs...)
}

func SourceRegions() map[listing.Source][]listing.Region {
	out := map[listing.Source][]listing.Region{}
	for _, src := range SupportedSources() {
		p, _ := NewProvider(src, nil)
		if rs, ok := p.(listing.RegionSearcher); ok {
			out[src] = rs.SearchRegions()
		}
	}
	return out
}

func SupportedSources() []listing.Source {
	var out []listing.Source
	for _, src := range listing.Sources {
		if _, err := NewProvider(src, nil); err == nil {
			out = append(out, src)
		}
	}
	return out
}

const LookupSites = "Zillow, Redfin, StreetEasy, Craigslist or Facebook Marketplace"

func LookupFor(rawURL string, runner apify.Runner) (listing.Lookup, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	var check func(string) (string, error)
	var lookup listing.Lookup
	switch host := strings.ToLower(u.Hostname()); {
	case host == "zillow.com" || strings.HasSuffix(host, ".zillow.com"):
		return zillow.New(runner, zillow.NewAutocomplete()), nil
	case redfin.IsHost(host):
		check, lookup = redfin.ListingURL, redfin.New(runner, zillow.NewAutocomplete())
	case craigslist.IsHost(host):
		check, lookup = craigslist.ListingURL, craigslist.New(runner, zillow.NewAutocomplete())
	case streeteasy.IsHost(host):
		check, lookup = streeteasy.ListingURL, streeteasy.New(runner, zillow.NewAutocomplete())
	case facebook.IsHost(host):
		check, lookup = facebook.ListingURL, facebook.New(runner, zillow.NewAutocomplete())
	default:
		return nil, fmt.Errorf("no lookup available for %q: use a listing from %s", u.Hostname(), LookupSites)
	}
	if _, err := check(rawURL); err != nil {
		return nil, err
	}
	return lookup, nil
}

func SplitAmenities(want, supported []listing.Amenity) (filterable, deferred []listing.Amenity) {
	for _, a := range want {
		if slices.Contains(supported, a) {
			filterable = append(filterable, a)
		} else {
			deferred = append(deferred, a)
		}
	}
	return filterable, deferred
}

func GroupBySupport(want []listing.Amenity, caps listing.Capabilities) map[listing.Support][]listing.Amenity {
	out := map[listing.Support][]listing.Amenity{}
	for _, a := range want {
		out[caps[a]] = append(out[caps[a]], a)
	}
	return out
}

func SourceCapabilities() map[listing.Source]map[profile.Mode]listing.Capabilities {
	out := map[listing.Source]map[profile.Mode]listing.Capabilities{}
	for _, src := range SupportedSources() {
		p, err := NewProvider(src, nil)
		if err != nil {
			continue
		}
		out[src] = map[profile.Mode]listing.Capabilities{}
		for _, m := range []profile.Mode{profile.ModeRent, profile.ModeBuy} {
			out[src][m] = listing.CapabilitiesOf(p, m.Offer())
		}
	}
	return out
}

func joinAmenities(as []listing.Amenity) string {
	names := make([]string, len(as))
	for i, a := range as {
		names[i] = string(a)
	}
	return strings.Join(names, ", ")
}
