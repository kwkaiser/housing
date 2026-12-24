package service

import (
	"errors"
	"strings"
	"testing"

	"git.kwkaiser.io/kwkaiser/housing/internal/apify"
	"git.kwkaiser.io/kwkaiser/housing/internal/config"
	"git.kwkaiser.io/kwkaiser/housing/internal/geo"
	"git.kwkaiser.io/kwkaiser/housing/internal/listing"
	"git.kwkaiser.io/kwkaiser/housing/internal/profile"
)

func TestSplitAmenities(t *testing.T) {
	filterable, deferred := SplitAmenities(
		[]listing.Amenity{listing.AmenityDishwasher, listing.AmenityParking},
		[]listing.Amenity{listing.AmenityParking},
	)
	if len(filterable) != 1 || filterable[0] != listing.AmenityParking || len(deferred) != 1 || deferred[0] != listing.AmenityDishwasher {
		t.Errorf("filterable=%v deferred=%v", filterable, deferred)
	}
}

func TestGroupBySupport(t *testing.T) {
	caps := listing.NewCapabilities([]listing.Amenity{listing.AmenityParking}, []listing.Amenity{listing.AmenityDishwasher})
	got := GroupBySupport([]listing.Amenity{listing.AmenityParking, listing.AmenityDishwasher, listing.AmenityFurnished}, caps)
	if len(got[listing.SupportSearch]) != 1 || len(got[listing.SupportResults]) != 1 || len(got[""]) != 1 || got[""][0] != listing.AmenityFurnished {
		t.Errorf("groups = %v", got)
	}
}

func TestSourceCapabilities(t *testing.T) {
	caps := SourceCapabilities()
	if len(caps) != len(SupportedSources()) {
		t.Fatalf("capabilities for %d sources, want %d", len(caps), len(SupportedSources()))
	}
	for src, byMode := range caps {
		for a := range byMode[profile.ModeBuy] {
			if a.RentOnly() {
				t.Errorf("%s advertises %s for buy mode", src, a)
			}
		}
	}
	if got := caps[listing.SourceZillow][profile.ModeRent][listing.AmenityFurnished]; got != listing.SupportEnrich {
		t.Errorf("zillow rent furnished = %q", got)
	}
	if got := caps[listing.SourceCraigslist][profile.ModeRent][listing.AmenityFurnished]; got != listing.SupportSearch {
		t.Errorf("craigslist rent furnished = %q", got)
	}
	if got := caps[listing.SourceFacebook][profile.ModeBuy]; len(got) != 0 {
		t.Errorf("facebook buy = %v", got)
	}
}

func TestFetchValidates(t *testing.T) {
	svc := openService(t, Config{DataDir: t.TempDir(), Keys: config.Config{ApifyToken: "x"}})
	cases := map[string]FetchOptions{
		"location":           {Sources: []listing.Source{listing.SourceZillow}, Mode: profile.ModeRent, Search: profile.Search{Limit: 1}},
		"limit":              {Sources: []listing.Source{listing.SourceZillow}, Mode: profile.ModeRent, Search: profile.Search{Location: "x"}},
		"one source":         {Mode: profile.ModeRent, Search: profile.Search{Location: "x", Limit: 1}},
		"unsupported source": {Sources: []listing.Source{"myspace"}, Mode: profile.ModeRent, Search: profile.Search{Location: "x", Limit: 1}},
		"enrich": {Sources: []listing.Source{listing.SourceZillow}, Mode: profile.ModeBuy,
			Search: profile.Search{Location: "x", Limit: 1, Amenities: []listing.Amenity{listing.AmenityDishwasher}}},
	}
	for want, o := range cases {
		if _, err := svc.Fetch(t.Context(), o, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}
}

func TestCarryOver(t *testing.T) {
	prev := listing.Listing{Source: listing.SourceZillow, SourceID: "1", Collages: []string{"c/0.jpg"}}
	prev = prev.WithAssessment("attic", listing.Assessment{Model: "m", Score: 42})
	fresh := []listing.Listing{
		{Source: listing.SourceZillow, SourceID: "1", Description: "updated"},
		{Source: listing.SourceRedfin, SourceID: "1"},
	}
	got := CarryOver([]listing.Listing{prev}, fresh)
	if a, ok := got[0].Assessment("attic", "m"); !ok || a.Score != 42 || got[0].Collages[0] != "c/0.jpg" || got[0].Description != "updated" {
		t.Errorf("re-fetched listing should keep prior assessments and collages: %+v", got[0])
	}
	if got[1].Assessments != nil {
		t.Error("carry over must match on source as well as id")
	}
}

func TestFreshGroups(t *testing.T) {
	beds := 2
	addr := listing.Address{Street: "23 Everett St", PostalCode: "02138"}
	l := func(source listing.Source, id string) listing.Listing {
		return listing.Listing{Source: source, SourceID: id, Offer: listing.OfferRent, Beds: &beds, Address: addr, Price: listing.Money{Cents: 280000, Currency: "USD"}}
	}
	stored := []listing.Listing{
		l(listing.SourceZillow, "z").WithAssessment("attic", listing.Assessment{Model: "m"}),
		{Source: listing.SourceZillow, SourceID: "old", Offer: listing.OfferRent, Address: listing.Address{Street: "1 Elm St"}},
	}
	fresh := []listing.Listing{l(listing.SourceFacebook, "f"), l(listing.SourceRedfin, "r")}

	got := FreshGroups(stored, fresh)
	if len(got) != 1 || got[0].Primary.SourceID != "z" || len(got[0].Others) != 2 {
		t.Errorf("fresh duplicates of an assessed listing should collapse onto it: %+v", got)
	}
}

func TestExclusive(t *testing.T) {
	dir := t.TempDir()
	svc, err := Open(t.Context(), Config{DataDir: dir, Exclusive: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(t.Context(), Config{DataDir: dir, Exclusive: true}); !errors.Is(err, ErrLocked) {
		t.Errorf("second exclusive open should fail: %v", err)
	}
	shared := openService(t, Config{DataDir: dir})
	if _, err := shared.Collections(t.Context()); err != nil {
		t.Errorf("a shared service should still read: %v", err)
	}
	svc.Close()
	again, err := Open(t.Context(), Config{DataDir: dir, Exclusive: true})
	if err != nil {
		t.Fatalf("open after close: %v", err)
	}
	again.Close()
}

func TestShareAmenities(t *testing.T) {
	sale := func(source listing.Source, id, street string, as ...listing.Amenity) listing.Listing {
		l := rental(source, id, street)
		l.Offer = listing.OfferSale
		l.Price = listing.Money{Cents: 80000000, Currency: "USD"}
		if len(as) > 0 {
			l.Amenities = map[listing.Amenity]bool{}
			for _, a := range as {
				l.Amenities[a] = true
			}
		}
		return l
	}
	shared := map[listing.Amenity]bool{listing.AmenityParking: true}
	redfin := sale(listing.SourceRedfin, "r1", "7 Windom St", listing.AmenityInUnitLaundry)
	alone := sale(listing.SourceRedfin, "r2", "31 Fairmount Ave")
	alone.Amenities = shared
	sibling := sale(listing.SourceRedfin, "r3", "1 Elm St")
	sibling.Amenities = shared
	fresh := [][]listing.Listing{
		{sale(listing.SourceZillow, "z1", "7 Windom St", listing.AmenityDishwasher, listing.AmenityInUnitLaundry)},
		{redfin, alone, sibling},
	}
	stored := []listing.Listing{
		sale(listing.SourceZillow, "z2", "31 Fairmount Ave", listing.AmenityDishwasher),
		func() listing.Listing {
			l := sale(listing.SourceZillow, "z3", "1 Elm St", listing.AmenityAirConditioning)
			l.Offer = listing.OfferRent
			return l
		}(),
	}

	ShareAmenities(listing.OfferSale, stored, fresh)

	if got := fresh[1][0].Amenities; !got[listing.AmenityDishwasher] || !got[listing.AmenityInUnitLaundry] {
		t.Errorf("redfin listing should take the dishwasher its zillow duplicate reports: %v", got)
	}
	if got := fresh[1][1].Amenities; !got[listing.AmenityDishwasher] || !got[listing.AmenityParking] {
		t.Errorf("a stored duplicate should also share its amenities: %v", got)
	}
	if got := fresh[1][2].Amenities; got[listing.AmenityAirConditioning] {
		t.Errorf("a duplicate offered for rent should not share amenities with a sale: %v", got)
	}
	if shared[listing.AmenityDishwasher] {
		t.Errorf("sharing must not write through a map other listings hold: %v", shared)
	}
}

func TestFetchFiltersToAreas(t *testing.T) {
	inside := rental(listing.SourceZillow, "in", "1 Inside St")
	inside.Coordinates = &listing.Coordinates{Lat: 42.35, Lng: -71.15}
	outside := rental(listing.SourceZillow, "out", "2 Outside St")
	outside.Coordinates = &listing.Coordinates{Lat: 42.5, Lng: -71.15}
	unplaced := rental(listing.SourceZillow, "nowhere", "3 Nowhere St")
	providers := map[listing.Source][]listing.Listing{
		listing.SourceZillow: {inside, outside, unplaced},
	}
	svc := openService(t, Config{
		DataDir: t.TempDir(),
		Keys:    config.Config{ApifyToken: "apify"},
		Clients: Clients{
			Apify:    func(string, float64) apify.Runner { return nil },
			Geocoder: fakeGeocoder{},
			Provider: func(source listing.Source, _ apify.Runner) (listing.Provider, error) {
				return fakeProvider{source: source, listings: providers[source]}, nil
			},
		},
	})
	area := geo.Polygon{Type: "Polygon", Coordinates: [][][]float64{{
		{-71.2, 42.3}, {-71.1, 42.3}, {-71.1, 42.4}, {-71.2, 42.4}, {-71.2, 42.3},
	}}}
	var logs logBuffer
	res, err := svc.Fetch(t.Context(), FetchOptions{
		Collection: "areas",
		Sources:    []listing.Source{listing.SourceZillow},
		Mode:       profile.ModeRent,
		Search:     profile.Search{Location: "Somerville, MA", Limit: 10, Areas: []geo.Polygon{area}},
	}, logs.logger())
	if err != nil {
		t.Fatal(err)
	}
	if res.Observed != 1 || res.Distinct != 1 || len(res.Listings) != 1 || res.Listings[0].SourceID != "in" {
		t.Errorf("observed=%d distinct=%d listings=%+v", res.Observed, res.Distinct, res.Listings)
	}
	if want := `msg="filtered to search areas" stage=fetch matching=1 total=3`; !strings.Contains(logs.String(), want) {
		t.Errorf("missing %q in\n%s", want, logs.String())
	}
}

func TestFetchMatchesOnSharedAmenities(t *testing.T) {
	beds := 2
	sale := func(source listing.Source, id string, as map[listing.Amenity]bool) listing.Listing {
		return listing.Listing{
			Source: source, SourceID: id, URL: "https://example.com/" + id, Offer: listing.OfferSale, Beds: &beds,
			Price:     listing.Money{Cents: 80000000, Currency: "USD"},
			Address:   listing.Address{Street: "7 Windom St", PostalCode: "02144", Formatted: "7 Windom St, Somerville, MA 02144"},
			Amenities: as,
		}
	}
	providers := map[listing.Source][]listing.Listing{
		listing.SourceZillow: {sale(listing.SourceZillow, "z1", map[listing.Amenity]bool{listing.AmenityDishwasher: true, listing.AmenityInUnitLaundry: true})},
		listing.SourceRedfin: {sale(listing.SourceRedfin, "r1", map[listing.Amenity]bool{listing.AmenityInUnitLaundry: true})},
	}
	root := t.TempDir()
	svc := openService(t, Config{
		DataDir: root + "/data",
		Keys:    config.Config{ApifyToken: "apify"},
		Clients: Clients{
			Apify: func(string, float64) apify.Runner { return nil },
			Provider: func(source listing.Source, _ apify.Runner) (listing.Provider, error) {
				return fakeProvider{source: source, listings: providers[source]}, nil
			},
			Geocoder: fakeGeocoder{},
		},
	})
	var logs logBuffer
	res, err := svc.Fetch(t.Context(), FetchOptions{
		Collection: "somerville-buy",
		Sources:    []listing.Source{listing.SourceZillow, listing.SourceRedfin},
		Mode:       profile.ModeBuy,
		Search:     profile.Search{Location: "02144", Limit: 10, Amenities: []listing.Amenity{listing.AmenityInUnitLaundry, listing.AmenityDishwasher}},
	}, logs.logger())
	if err != nil {
		t.Fatal(err)
	}
	if res.Observed != 2 || res.Distinct != 1 {
		t.Errorf("observed=%d distinct=%d, want both sources kept and collapsed to one home", res.Observed, res.Distinct)
	}
	if want := `msg=filtered stage=fetch source=redfin after=search matching=1 total=1`; !strings.Contains(logs.String(), want) {
		t.Errorf("missing %q in\n%s", want, logs.String())
	}
}
