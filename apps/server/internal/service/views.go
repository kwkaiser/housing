package service

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"git.kwkaiser.io/kwkaiser/housing/internal/collection"
	"git.kwkaiser.io/kwkaiser/housing/internal/listing"
	"git.kwkaiser.io/kwkaiser/housing/internal/listing/dedupe"
	"git.kwkaiser.io/kwkaiser/housing/internal/media"
	"git.kwkaiser.io/kwkaiser/housing/internal/profile"
	"git.kwkaiser.io/kwkaiser/housing/internal/report"
	"git.kwkaiser.io/kwkaiser/housing/internal/store"
)

type DayOptions struct {
	Day          string
	Dealbreakers bool
	Hidden       bool
}

type Status string

const (
	StatusNew     Status = "new"
	StatusChanged Status = "changed"
	StatusRepeat  Status = "repeat"
)

type ListingRow struct {
	report.Row
	Day                string
	FirstSeen          string
	Status             Status
	PreviousPriceCents *int64
	Favorite           bool
	Hidden             bool
}

func (r ListingRow) New() bool {
	return r.Status == StatusNew
}

func (r ListingRow) Repeat() bool {
	return r.Status == StatusRepeat
}

func (r ListingRow) PriceChange() int64 {
	if r.PreviousPriceCents == nil {
		return 0
	}
	return r.Listing.Price.Cents - *r.PreviousPriceCents
}

type CollectionDayView struct {
	Collection  collection.Collection
	Collections []collection.Collection
	Days        []store.DayCount
	Day         string
	Requested   string
	Prev        string
	Next        string
	Listings    int
	Graded      int
	Hidden      int
	Unlisted    int
	Stale       bool
	Models      []string
	Profiles    []ProfileView
	Rows        []ListingRow
}

type ProfileView struct {
	ID         string
	Name       string
	Summary    string
	Wants      []CriterionView
	Avoids     []CriterionView
	References []ReferenceView
}

type CriterionView struct {
	ID          string
	Label       string
	Importance  profile.Importance
	Dealbreaker bool
}

type ReferenceView struct {
	Source   listing.Source
	SourceID string
	URL      string
	Address  string
	Collages []string
	Photos   []string
	Scores   map[string]float64
}

func (s *Service) CollectionDay(ctx context.Context, collectionID string, o DayOptions) (CollectionDayView, error) {
	db, err := s.catalog(ctx)
	if err != nil {
		return CollectionDayView{}, err
	}
	var v CollectionDayView
	if v.Collection, err = db.Collection(ctx, collectionID); err != nil {
		return v, err
	}
	if v.Collections, err = db.Collections(ctx); err != nil {
		return v, err
	}
	templates, err := s.templates(ctx, db, v.Collection.Profiles)
	if err != nil {
		return v, err
	}
	if v.Days, err = db.CollectionDays(ctx, collectionID); err != nil {
		return v, err
	}
	i := pickDay(v.Days, o.Day)
	if i < 0 {
		v.Profiles = profileViews(templates, modelsFor(v.Collection, nil))
		return v, nil
	}
	v.Day, v.Listings = v.Days[i].Day, v.Days[i].Listings
	if o.Day != "" && o.Day != v.Day {
		v.Requested = o.Day
	}
	if i > 0 {
		v.Prev = v.Days[i-1].Day
	}
	if i < len(v.Days)-1 {
		v.Next = v.Days[i+1].Day
	}

	listings, err := db.LoadDay(ctx, v.Day, collectionID)
	if err != nil {
		return v, err
	}
	history, err := db.History(ctx, collectionID)
	if err != nil {
		return v, err
	}
	favorites, err := db.FavoriteKeys(ctx)
	if err != nil {
		return v, err
	}
	hidden, err := db.HiddenKeys(ctx)
	if err != nil {
		return v, err
	}
	r := report.Build(reportTemplates(templates), listings, reportOptions(v.Collection))
	v.Graded = len(r.Rows)
	v.Models = modelsFor(v.Collection, r.Models)
	for _, row := range r.Rows {
		if len(row.Dealbreakers) > 0 && !o.Dealbreakers {
			v.Hidden++
			continue
		}
		if hidden[store.Key(row.Listing)] && !o.Hidden {
			v.Unlisted++
			continue
		}
		lr := ListingRow{Row: row, Day: v.Day, Favorite: favorites[store.Key(row.Listing)], Hidden: hidden[store.Key(row.Listing)]}
		lr.FirstSeen, lr.Status, lr.PreviousPriceCents = sightings(v.Day, history[store.Key(row.Listing)])
		lr.Rank = len(v.Rows) + 1
		v.Stale = v.Stale || row.Stale
		for _, g := range row.Grades {
			v.Stale = v.Stale || g.Stale
		}
		v.Rows = append(v.Rows, lr)
	}
	v.Profiles = profileViews(templates, v.Models)
	return v, nil
}

func pickDay(days []store.DayCount, want string) int {
	if len(days) == 0 {
		return -1
	}
	if _, err := time.Parse(store.DayLayout, want); err != nil {
		return len(days) - 1
	}
	best := 0
	for i, d := range days {
		if d.Day <= want {
			best = i
		}
	}
	return best
}

func modelsFor(c collection.Collection, seen []string) []string {
	if len(seen) == 0 && c.Model != "" {
		return []string{c.Model}
	}
	return seen
}

func sightings(day string, seen []store.Sighting) (string, Status, *int64) {
	first := day
	if len(seen) > 0 {
		first = min(seen[0].Day, day)
	}
	var previous, current *store.Sighting
	for i, s := range seen {
		if s.Day == day {
			current = &seen[i]
		}
		if s.Day >= day {
			break
		}
		previous = &seen[i]
	}
	if previous == nil {
		return first, StatusNew, nil
	}
	price := previous.PriceCents
	if current != nil && (current.PriceCents != price || current.InputHash != "" && current.InputHash != previous.InputHash) {
		return first, StatusChanged, &price
	}
	return first, StatusRepeat, &price
}

func profileViews(templates []template, models []string) []ProfileView {
	out := make([]ProfileView, len(templates))
	for i, t := range templates {
		out[i] = profileView(t.Template, models)
	}
	return out
}

func profileView(t report.Template, models []string) ProfileView {
	p := t.Profile
	v := ProfileView{ID: p.ID, Name: p.Name, Summary: p.Summary}
	for _, c := range p.Want {
		v.Wants = append(v.Wants, CriterionView{ID: c.ID, Label: c.Label, Importance: c.Importance})
	}
	for _, c := range p.Avoid {
		v.Avoids = append(v.Avoids, CriterionView{ID: c.ID, Label: c.Label, Importance: c.Importance, Dealbreaker: c.Importance == profile.Essential})
	}
	for _, ref := range t.References {
		v.References = append(v.References, referenceView(p, ref, models))
	}
	return v
}

func referenceView(p profile.Profile, ref listing.Listing, models []string) ReferenceView {
	r := ReferenceView{Source: ref.Source, SourceID: ref.SourceID, URL: ref.URL, Address: report.AddressLine(ref), Collages: ref.Collages, Scores: map[string]float64{}}
	for _, m := range models {
		if s, ok := profile.ReferenceScore(p, []listing.Listing{ref}, m); ok {
			r.Scores[m] = s
		}
	}
	return r
}

type ProfileDetailView struct {
	Profile     profile.Profile
	Inherited   []InheritedCriterion
	References  []ReferenceView
	Collections []string
}

type InheritedCriterion struct {
	Profile     string
	ProfileName string
	profile.Criterion
}

func (s *Service) ProfileDetail(ctx context.Context, id string) (ProfileDetailView, error) {
	db, err := s.catalog(ctx)
	if err != nil {
		return ProfileDetailView{}, err
	}
	var v ProfileDetailView
	if v.Profile, err = db.Profile(ctx, id); err != nil {
		return v, err
	}
	all, err := db.Profiles(ctx)
	if err != nil {
		return v, err
	}
	effective := v.Profile
	if !v.Profile.IsAvoid() {
		for _, ap := range all {
			if !ap.IsAvoid() {
				continue
			}
			for _, c := range ap.Avoid {
				v.Inherited = append(v.Inherited, InheritedCriterion{Profile: ap.ID, ProfileName: ap.Name, Criterion: c})
			}
		}
		if effective, err = profile.Effective(v.Profile, all); err != nil {
			return v, err
		}
	}
	refs, err := db.ReferenceListings(ctx, effective)
	if err != nil {
		return v, err
	}
	for _, ref := range own(effective, refs) {
		r := referenceView(effective, ref, slices.Sorted(maps.Keys(ref.Assessments[id])))
		r.Photos = s.StoredPhotos(ctx, ref, 0)
		v.References = append(v.References, r)
	}
	cs, err := db.Collections(ctx)
	if err != nil {
		return v, err
	}
	for _, c := range cs {
		if slices.Contains(c.Profiles, id) {
			v.Collections = append(v.Collections, c.ID)
		}
	}
	return v, nil
}

type ListingView struct {
	Listing    listing.Listing
	Collection string
	Day        string
	AlsoListed []listing.Listing
	History    []store.Sighting
	Grades     []GradeView
	Favorite   bool
	Hidden     bool
}

type GradeView struct {
	Profile ProfileView
	report.Grade
	Models []ModelView
}

type ModelView struct {
	Model string
	Stale bool
	listing.Assessment
	Wants  []ResultView
	Avoids []ResultView
}

type ResultView struct {
	CriterionView
	listing.CriterionResult
}

type ListingOptions struct {
	Collection string
	Day        string
}

func (s *Service) ListingDetail(ctx context.Context, source listing.Source, sourceID string, o ListingOptions) (ListingView, error) {
	db, err := s.catalog(ctx)
	if err != nil {
		return ListingView{}, err
	}
	v := ListingView{Collection: o.Collection}
	if v.Listing, err = db.CurrentListing(ctx, source, sourceID); err != nil {
		return v, err
	}
	var c collection.Collection
	if o.Collection != "" {
		if c, err = db.Collection(ctx, o.Collection); err != nil {
			return v, err
		}
		if err := s.listingOnDay(ctx, db, &v, o.Day); err != nil {
			return v, err
		}
	}
	if v.History, err = db.ListingHistory(ctx, source, sourceID); err != nil {
		return v, err
	}
	if v.Favorite, err = db.IsFavorite(ctx, source, sourceID); err != nil {
		return v, err
	}
	if v.Hidden, err = db.IsHidden(ctx, source, sourceID); err != nil {
		return v, err
	}

	ids := c.Profiles
	if o.Collection == "" {
		if ids, err = assessedProfiles(ctx, db, v.Listing); err != nil {
			return v, err
		}
	}
	if len(ids) == 0 {
		return v, nil
	}
	templates, err := s.templates(ctx, db, ids)
	if err != nil {
		return v, err
	}
	r := report.Build(reportTemplates(templates), []listing.Listing{v.Listing}, report.Options{Model: c.Model, IncludeStale: true, Dealbreakers: true})
	if len(r.Rows) == 0 {
		return v, nil
	}
	for _, t := range templates {
		g, ok := r.Rows[0].Grades[t.Profile.ID]
		if !ok {
			continue
		}
		v.Grades = append(v.Grades, gradeView(t.Template, g, v.Listing, r.Models))
	}
	return v, nil
}

func (s *Service) listingOnDay(ctx context.Context, db *store.Store, v *ListingView, day string) error {
	days, err := db.CollectionDays(ctx, v.Collection)
	if err != nil {
		return err
	}
	i := pickDay(days, day)
	if i < 0 {
		return nil
	}
	v.Day = days[i].Day
	listings, err := db.LoadDay(ctx, v.Day, v.Collection)
	if err != nil {
		return err
	}
	k := store.Key(v.Listing)
	for _, g := range dedupe.Groups(listings) {
		members := g.Members()
		j := slices.IndexFunc(members, func(l listing.Listing) bool { return store.Key(l) == k })
		if j < 0 {
			continue
		}
		v.Listing = members[j]
		v.AlsoListed = slices.Delete(members, j, j+1)
		return nil
	}
	return nil
}

func assessedProfiles(ctx context.Context, db *store.Store, l listing.Listing) ([]string, error) {
	ps, err := db.Profiles(ctx)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, p := range ps {
		if _, ok := l.Assessments[p.ID]; ok && !p.IsAvoid() {
			ids = append(ids, p.ID)
		}
	}
	return ids, nil
}

func gradeView(t report.Template, g report.Grade, l listing.Listing, models []string) GradeView {
	pv := profileView(t, models)
	v := GradeView{Profile: pv, Grade: g}
	hash, input := t.Profile.Hash(), profile.InputHash(l)
	for _, m := range slices.Sorted(maps.Keys(g.ByModel)) {
		a := g.ByModel[m]
		v.Models = append(v.Models, ModelView{
			Model:      m,
			Stale:      a.ProfileHash != hash || a.InputHash != input,
			Assessment: a,
			Wants:      results(pv.Wants, a.Want),
			Avoids:     results(pv.Avoids, a.Avoid),
		})
	}
	return v
}

func results(criteria []CriterionView, rs []listing.CriterionResult) []ResultView {
	byID := make(map[string]CriterionView, len(criteria))
	for _, c := range criteria {
		byID[c.ID] = c
	}
	out := make([]ResultView, len(rs))
	for i, r := range rs {
		c, ok := byID[r.ID]
		if !ok {
			c = CriterionView{ID: r.ID, Label: r.ID}
		}
		out[i] = ResultView{CriterionView: c, CriterionResult: r}
	}
	return out
}

var ErrInvalidMediaKey = errors.New("invalid media key")

func (s *Service) MediaPath(key string) (string, error) {
	if !ValidMediaKey(key) {
		return "", ErrInvalidMediaKey
	}
	return s.images().Path(key), nil
}

func (s *Service) Thumbnail(ctx context.Context, l listing.Listing) string {
	if keys := s.StoredPhotos(ctx, l, 1); len(keys) > 0 {
		return keys[0]
	}
	return ""
}

func (s *Service) ListingGallery(ctx context.Context, source listing.Source, sourceID string) ([]string, error) {
	db, err := s.catalog(ctx)
	if err != nil {
		return nil, err
	}
	l, err := db.CurrentListing(ctx, source, sourceID)
	if err != nil {
		return nil, err
	}
	return s.StoredPhotos(ctx, l, 0), nil
}

func (s *Service) StoredPhotos(ctx context.Context, l listing.Listing, limit int) []string {
	if len(l.Collages) == 0 {
		return nil
	}
	images := s.images()
	var keys []string
	for _, u := range l.Photos[:min(len(l.Photos), media.DefaultMaxPhotos)] {
		key := media.PhotoKey(u)
		if ok, err := images.Has(ctx, key); err == nil && ok {
			if keys = append(keys, key); len(keys) == limit {
				break
			}
		}
	}
	return keys
}

func ValidMediaKey(key string) bool {
	if !strings.HasPrefix(key, "photos/") && !strings.HasPrefix(key, "collages/") {
		return false
	}
	if strings.ContainsAny(key, "\\\x00") || path.Clean(key) != key {
		return false
	}
	return !slices.Contains(strings.Split(key, "/"), "..")
}

func reportOptions(c collection.Collection) report.Options {
	return report.Options{Offer: c.Mode.Offer(), Model: c.Model, IncludeStale: true, Dealbreakers: true}
}

type RangeRow struct {
	ListingRow
	Ungraded bool
}

type SpanOptions struct {
	From         string
	To           string
	Dealbreakers bool
	Hidden       bool
}

func (s *Service) CollectionSpan(ctx context.Context, collectionID string, o SpanOptions) (CollectionDayView, error) {
	r, err := s.CollectionRange(ctx, collectionID, o.From, o.To)
	if err != nil {
		return CollectionDayView{}, err
	}
	db, err := s.catalog(ctx)
	if err != nil {
		return CollectionDayView{}, err
	}
	v := CollectionDayView{Collection: r.Collection, Days: r.Days, Listings: len(r.Rows)}
	if v.Collections, err = db.Collections(ctx); err != nil {
		return v, err
	}
	templates, err := s.templates(ctx, db, v.Collection.Profiles)
	if err != nil {
		return v, err
	}
	favorites, err := db.FavoriteKeys(ctx)
	if err != nil {
		return v, err
	}
	var rows []ListingRow
	for _, rr := range r.Rows {
		if !rr.Ungraded {
			rows = append(rows, rr.ListingRow)
		}
	}
	slices.SortStableFunc(rows, func(a, b ListingRow) int {
		return cmp.Or(cmp.Compare(min(len(a.Dealbreakers), 1), min(len(b.Dealbreakers), 1)), cmp.Compare(b.Match, a.Match))
	})
	v.Graded = len(rows)
	for _, row := range rows {
		if len(row.Dealbreakers) > 0 && !o.Dealbreakers {
			v.Hidden++
			continue
		}
		if row.Hidden && !o.Hidden {
			v.Unlisted++
			continue
		}
		row.Favorite = favorites[store.Key(row.Listing)]
		if o.From != "" && row.FirstSeen >= o.From {
			row.Status = StatusNew
		}
		row.Rank = len(v.Rows) + 1
		v.Stale = v.Stale || row.Stale
		for _, g := range row.Grades {
			v.Stale = v.Stale || g.Stale
		}
		v.Rows = append(v.Rows, row)
	}
	v.Models = modelsFor(v.Collection, nil)
	v.Profiles = profileViews(templates, v.Models)
	return v, nil
}

type CollectionRangeView struct {
	Collection collection.Collection
	Days       []store.DayCount
	Rows       []RangeRow
}

func (s *Service) CollectionRange(ctx context.Context, collectionID, from, to string) (CollectionRangeView, error) {
	vs, err := s.CollectionRanges(ctx, []string{collectionID}, from, to)
	if err != nil {
		return CollectionRangeView{}, err
	}
	return vs[0], nil
}

func (s *Service) CollectionRanges(ctx context.Context, collectionIDs []string, from, to string) ([]CollectionRangeView, error) {
	db, err := s.catalog(ctx)
	if err != nil {
		return nil, err
	}
	hidden, err := db.HiddenKeys(ctx)
	if err != nil {
		return nil, err
	}
	cached := map[string]template{}
	out := make([]CollectionRangeView, 0, len(collectionIDs))
	for _, id := range collectionIDs {
		v, err := s.collectionRange(ctx, db, id, from, to, hidden, cached)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Service) cachedTemplates(ctx context.Context, db *store.Store, ids []string, cached map[string]template) ([]template, error) {
	if len(ids) == 0 {
		return s.templates(ctx, db, ids)
	}
	var missing []string
	for _, id := range ids {
		if _, ok := cached[id]; !ok {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		loaded, err := s.templates(ctx, db, missing)
		if err != nil {
			return nil, err
		}
		for i, id := range missing {
			cached[id] = loaded[i]
		}
	}
	out := make([]template, len(ids))
	for i, id := range ids {
		out[i] = cached[id]
	}
	return out, nil
}

func (s *Service) collectionRange(ctx context.Context, db *store.Store, collectionID, from, to string, hidden map[string]bool, cached map[string]template) (CollectionRangeView, error) {
	var v CollectionRangeView
	var err error
	if v.Collection, err = db.Collection(ctx, collectionID); err != nil {
		return v, err
	}
	if v.Days, err = db.CollectionDays(ctx, collectionID); err != nil {
		return v, err
	}
	templates, err := s.cachedTemplates(ctx, db, v.Collection.Profiles, cached)
	if err != nil {
		return v, err
	}
	history, err := db.History(ctx, collectionID)
	if err != nil {
		return v, err
	}
	byDay, err := db.LoadDays(ctx, collectionID, from, to)
	if err != nil {
		return v, err
	}
	index := map[string]int{}
	for _, d := range v.Days {
		if from != "" && d.Day < from || to != "" && d.Day > to {
			continue
		}
		listings := byDay[d.Day]
		add := func(rr RangeRow) {
			key := store.Key(rr.Listing)
			rr.FirstSeen, rr.Status, rr.PreviousPriceCents = sightings(d.Day, history[key])
			rr.Hidden = hidden[key]
			if i, ok := index[key]; ok {
				v.Rows[i] = rr
				return
			}
			index[key] = len(v.Rows)
			v.Rows = append(v.Rows, rr)
		}
		graded := map[string]bool{}
		for _, row := range report.Build(reportTemplates(templates), listings, reportOptions(v.Collection)).Rows {
			graded[store.Key(row.Listing)] = true
			for _, also := range row.AlsoListed {
				graded[string(also.Source)+"/"+also.SourceID] = true
			}
			add(RangeRow{ListingRow: ListingRow{Row: row, Day: d.Day}})
		}
		for _, g := range dedupe.Groups(listings) {
			if g.Primary.Offer != v.Collection.Mode.Offer() || slices.ContainsFunc(g.Members(), func(l listing.Listing) bool { return graded[store.Key(l)] }) {
				continue
			}
			add(RangeRow{ListingRow: ListingRow{Row: report.Row{Listing: g.Primary}, Day: d.Day}, Ungraded: true})
		}
	}
	return v, nil
}
