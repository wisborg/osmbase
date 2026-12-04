package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wisborg/osmbase/boundary"
	"github.com/wisborg/osmbase/osmbasetest"
)

// extractFile writes a synthetic extract holding one named boundary and
// returns its path.
func extractFile(t *testing.T, dir, name string) string {
	t.Helper()
	e := osmbasetest.NewExtract().
		Node(1, -33.70, 151.10).
		Node(2, -33.70, 151.20).
		Node(3, -33.60, 151.20).
		Node(4, -33.60, 151.10).
		Way(10, []int64{1, 2, 3}).
		Way(11, []int64{3, 4, 1})
	e.Relation(100, []osmbasetest.ExtractMember{
		{Type: "way", ID: 10, Role: "outer"},
		{Type: "way", ID: 11, Role: "outer"},
	}, "boundary", "administrative", "admin_level", "9", "name", "Hornsby")

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, e.Bytes(), 0o644); err != nil {
		t.Fatalf("writing the extract: %v", err)
	}
	return path
}

func runBoundaries(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errb bytes.Buffer
	err = boundariesCommand(context.Background(), args, &out, &errb)
	return out.String(), errb.String(), err
}

// The end of the pipeline: an extract on disk becomes a file that answers
// containment.
func TestBoundariesFromALocalExtract(t *testing.T) {
	dir := t.TempDir()
	src := extractFile(t, dir, "sydney.osm.pbf")
	store := filepath.Join(dir, "store")

	stdout, stderr, err := runBoundaries(t, "--store", store, "--osm", src, "--yes")
	if err != nil {
		t.Fatalf("boundaries --osm: %v\n%s", err, stderr)
	}

	// The extract is the user's file and this did not fetch it, so it stays.
	if _, err := os.Stat(src); err != nil {
		t.Errorf("the extract this was pointed at is gone: %v", err)
	}

	out := filepath.Join(boundary.Dir(store), "osm_sydney.osmb")
	f, err := os.Open(out)
	if err != nil {
		t.Fatalf("opening what it wrote: %v", err)
	}
	defer f.Close()
	set, err := boundary.ReadDerived(f)
	if err != nil {
		t.Fatalf("ReadDerived: %v", err)
	}
	if set.Len() != 1 {
		t.Fatalf("the file holds %d areas, want 1", set.Len())
	}
	a, ok := set.At(-33.65, 151.15)
	if !ok || a.Name != "Hornsby" {
		t.Errorf("a point inside the boundary resolved to %q (%v), want Hornsby", a.Name, ok)
	}

	// The licence obligation travels in the file, not only in the terminal.
	if got := set.Provenance().Attribution; !strings.Contains(got, "ODbL") {
		t.Errorf("the file's attribution is %q", got)
	}
	// The BASE name, not the path it was read from. This file exists to be
	// handed to other people -- that is the whole share-alike argument the
	// command prints -- and the path carries a username and whatever the
	// directory is called. The provenance only has to tell two stores' files
	// apart.
	if got := set.Provenance().Source; got != filepath.Base(src) {
		t.Errorf("the file says it came from %q, want just %q", got, filepath.Base(src))
	}
	if strings.Contains(set.Provenance().Source, string(os.PathSeparator)) {
		t.Errorf("the file carries a path: %q", set.Provenance().Source)
	}

	// And in the terminal, before the file exists rather than after.
	if !strings.Contains(stderr, "DERIVATIVE DATABASE") || !strings.Contains(stderr, "ODbL") {
		t.Errorf("the run did not state the share-alike obligation:\n%s", stderr)
	}
	if !strings.Contains(stdout, "passes the ODbL with it") {
		t.Errorf("the summary did not say what passing the file on means:\n%s", stdout)
	}
}

// A fetched extract is this command's own doing, so it clears up after
// itself -- half a gigabyte left behind is not the command's to decide.
func TestBoundariesDeletesTheExtractItFetched(t *testing.T) {
	dir := t.TempDir()
	body, err := os.ReadFile(extractFile(t, dir, "src.osm.pbf"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(body)
	}))
	defer srv.Close()

	store := filepath.Join(dir, "store")
	for _, tc := range []struct {
		name string
		args []string
		kept bool
	}{
		{"deleted by default", nil, false},
		{"kept when asked", []string{"--keep-extract"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"--store", store, "--osm", srv.URL + "/hornsby-latest.osm.pbf", "--yes"}, tc.args...)
			if _, stderr, err := runBoundaries(t, args...); err != nil {
				t.Fatalf("boundaries --osm: %v\n%s", err, stderr)
			}
			extract := filepath.Join(boundary.Dir(store), "extract_hornsby.osm.pbf")
			_, err := os.Stat(extract)
			if tc.kept && err != nil {
				t.Errorf("--keep-extract did not keep it: %v", err)
			}
			if !tc.kept && err == nil {
				t.Error("the fetched extract was left behind")
			}
			// Either way the boundaries were built.
			if _, err := os.Stat(filepath.Join(boundary.Dir(store), "osm_hornsby.osmb")); err != nil {
				t.Errorf("no boundary file: %v", err)
			}
		})
	}
}

// Saying no must leave nothing at all.
func TestBoundariesAsksBeforeFetching(t *testing.T) {
	dir := t.TempDir()
	src := extractFile(t, dir, "sydney.osm.pbf")
	store := filepath.Join(dir, "store")

	// Stdin is not a terminal under test, and confirmBoundaries reads a
	// closed stdin as a no.
	stdout, _, err := runBoundaries(t, "--store", store, "--osm", src)
	if err != nil {
		t.Fatalf("boundaries: %v", err)
	}
	if !strings.Contains(stdout, "stopped") {
		t.Errorf("declining did not say so:\n%s", stdout)
	}
	if _, err := os.Stat(filepath.Join(boundary.Dir(store), "osm_sydney.osmb")); err == nil {
		t.Error("a file was written after the prompt was declined")
	}
}

func TestBoundariesOSMArgumentsAreChecked(t *testing.T) {
	dir := t.TempDir()
	src := extractFile(t, dir, "sydney.osm.pbf")
	store := filepath.Join(dir, "store")

	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"a level that is not one", []string{"--osm", src, "--levels", "99"}, "admin_level"},
		{"a level that is not a number", []string{"--osm", src, "--levels", "suburb"}, "admin_level"},
		{"a scheme this does not fetch", []string{"--osm", "ftp://host/x.pbf"}, "scheme"},
		{"a region that would leave the store", []string{"--osm", src, "--region", "../escape"}, "region"},
		{"--region without --osm", []string{"--region", "x"}, "only means something"},
		{"--levels without --osm", []string{"--levels", "9"}, "only means something"},
		{"--keep-extract without --osm", []string{"--keep-extract"}, "only means something"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := runBoundaries(t, append([]string{"--store", store, "--yes"}, tc.args...)...)
			if err == nil {
				t.Fatal("accepted")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q, want it to mention %q", err, tc.want)
			}
		})
	}
}

// An extract carrying nothing at the levels asked for is not a failure: it is
// a fact about how that region is mapped, and the message has to say so or
// the user goes looking for a broken download.
func TestAnExtractWithNoBoundariesAtTheseLevelsExplainsItself(t *testing.T) {
	dir := t.TempDir()
	src := extractFile(t, dir, "sydney.osm.pbf")
	store := filepath.Join(dir, "store")

	stdout, _, err := runBoundaries(t, "--store", store, "--osm", src, "--levels", "4", "--yes")
	if err == nil {
		// Read returns ErrNoBoundaries, which the command surfaces.
		if !strings.Contains(stdout, "how the region is mapped") {
			t.Errorf("no explanation of an empty result:\n%s", stdout)
		}
		return
	}
	if !strings.Contains(err.Error(), "no administrative boundaries") {
		t.Errorf("error %q, want it to say the extract holds none at these levels", err)
	}
}

// The report lists the levels locate ranks below a state, and warns when the
// most numerous of them is coarser than a suburb: Denmark's municipalities,
// not Sydney's suburbs under their councils. The country, the states and a
// city's extent are not listed, because locate does not rank them below a
// region; a kind that is not a number is, because locate does.
func TestBoundaries_TheReportSaysWhetherTheFileHoldsSuburbs(t *testing.T) {
	// A side of s degrees at 55°N is about 111·s × 64·s km.
	square := func(lat, lon, side float64) boundary.Ring {
		return boundary.Ring{{Lat: lat, Lon: lon}, {Lat: lat, Lon: lon + side}, {Lat: lat + side, Lon: lon + side}, {Lat: lat + side, Lon: lon}}
	}
	area := func(name, kind string, side float64) boundary.Area {
		return boundary.NewArea(name, kind, []boundary.Polygon{{Outer: square(55, 9, side)}})
	}
	for _, tc := range []struct {
		name  string
		areas []boundary.Area
		kinds []string
		warn  bool
	}{
		{"municipalities", []boundary.Area{
			area("Danmark", "2", 5), area("Region Midtjylland", "4", 2),
			area("Horsens Kommune", "7", 0.3), area("Hedensted Kommune", "7", 0.3), area("A Sogn", "9", 0.01),
		}, []string{"7", "9"}, true},
		{"suburbs under councils", []boundary.Area{
			area("Council", "6", 0.3), area("Hornsby", "9", 0.03), area("Waitara", "9", 0.03),
			area("Sydney", "city", 1), area("Hornsby", "town", 0.05), area("Old Town", "quarter", 0.01),
		}, []string{"6", "9", "quarter"}, false},
		{"states alone", []boundary.Area{
			area("Australia", "2", 5), area("New South Wales", "4", 2), area("Sydney", "city", 1),
		}, nil, false},
		// As many suburbs as councils is a file of suburbs, whichever the
		// list puts last.
		{"councils and suburbs as many", []boundary.Area{
			area("A Council", "6", 0.3), area("B Council", "6", 0.3),
			area("Hornsby", "9", 0.03), area("Waitara", "9", 0.03),
		}, []string{"6", "9"}, false},
		{"suburbs and districts as many", []boundary.Area{
			area("Hornsby", "9", 0.03), area("Waitara", "9", 0.03),
			area("North", "district", 0.3), area("South", "district", 0.3),
		}, []string{"9", "district"}, false},
	} {
		sizes := levelSizes(tc.areas)
		var kinds []string
		for _, s := range sizes {
			kinds = append(kinds, s.kind)
		}
		if strings.Join(kinds, ",") != strings.Join(tc.kinds, ",") {
			t.Errorf("%s: the report lists %v, want %v", tc.name, kinds, tc.kinds)
		}
		if _, got := coarse(sizes); got != tc.warn {
			t.Errorf("%s: coarse %v, want %v", tc.name, got, tc.warn)
		}

		// What the person acts on goes where the rest of the advice does.
		var stderr, stdout strings.Builder
		writeLevelSizes(&stderr, &stdout, sizes)
		if got := strings.Contains(stdout.String(), "rather than a suburb"); got != tc.warn {
			t.Errorf("%s: warned on stdout %v, want %v:\n%s", tc.name, got, tc.warn, stdout.String())
		}
		if got := strings.Contains(stdout.String(), "holds no area below a state"); got != (len(tc.kinds) == 0) {
			t.Errorf("%s: said the file holds nothing below a state %v:\n%s", tc.name, got, stdout.String())
		}
	}
}

// The report names a kind that is not an admin_level as itself, and the
// middle of an even number of sizes is between the two middle ones.
func TestBoundaries_TheReportNamesKindsAndTheirMiddle(t *testing.T) {
	quarters := []boundary.Area{
		boundary.NewArea("Old Town", "quarter", []boundary.Polygon{{Outer: boundary.Ring{{Lat: 55, Lon: 9}, {Lat: 55, Lon: 9.3}, {Lat: 55.3, Lon: 9.3}, {Lat: 55.3, Lon: 9}}}}),
	}
	var stderr, stdout strings.Builder
	writeLevelSizes(&stderr, &stdout, levelSizes(quarters))
	if out := stderr.String() + stdout.String(); strings.Contains(out, "admin_level quarter") || !strings.Contains(stdout.String(), `at "quarter"`) {
		t.Errorf("a kind that is not a number is named as an admin_level, or not at all:\n%s", out)
	}

	for _, tc := range []struct {
		sizes []float64
		want  float64
	}{
		{[]float64{20, 400}, 210},
		{[]float64{1, 2, 30}, 2},
		{[]float64{5}, 5},
	} {
		if got := median(tc.sizes); got != tc.want {
			t.Errorf("median(%v) = %v, want %v", tc.sizes, got, tc.want)
		}
	}
}

// A file with nothing below the states changes no answer locate gives, so
// the report does not send the person to locate after saying so.
func TestBoundaries_AFileOfStatesIsNotFollowedByALookup(t *testing.T) {
	for _, tc := range []struct {
		level  string
		lookup bool
	}{
		{"9", true},
		{"4", false},
	} {
		dir := t.TempDir()
		e := osmbasetest.NewExtract().
			Node(1, -33.70, 151.10).
			Node(2, -33.70, 151.20).
			Node(3, -33.60, 151.20).
			Node(4, -33.60, 151.10).
			Way(10, []int64{1, 2, 3}).
			Way(11, []int64{3, 4, 1})
		e.Relation(100, []osmbasetest.ExtractMember{
			{Type: "way", ID: 10, Role: "outer"},
			{Type: "way", ID: 11, Role: "outer"},
		}, "boundary", "administrative", "admin_level", tc.level, "name", "Somewhere")
		src := filepath.Join(dir, "somewhere.osm.pbf")
		if err := os.WriteFile(src, e.Bytes(), 0o644); err != nil {
			t.Fatalf("writing the extract: %v", err)
		}
		stdout, stderr, err := runBoundaries(t, "--store", filepath.Join(dir, "store"), "--osm", src, "--yes")
		if err != nil {
			t.Fatalf("level %s: boundaries --osm: %v\n%s", tc.level, err, stderr)
		}
		if got := strings.Contains(stdout, "Now: osmbase locate"); got != tc.lookup {
			t.Errorf("level %s: suggested locate %v, want %v:\n%s", tc.level, got, tc.lookup, stdout)
		}
	}
}

// A file answers more than its areas below the states: a city's extent the
// City level, a national border the country under --country-from osm. The
// advice after the build follows what it answers.
func TestBoundaries_TheNextLookupFollowsWhatTheFileAnswers(t *testing.T) {
	ring := boundary.Ring{{Lat: 0, Lon: 0}, {Lat: 0, Lon: 1}, {Lat: 1, Lon: 1}, {Lat: 1, Lon: 0}}
	area := func(kind string) boundary.Area {
		return boundary.NewArea("A", kind, []boundary.Polygon{{Outer: ring}})
	}
	for _, tc := range []struct {
		name  string
		areas []boundary.Area
		local bool
		want  string
	}{
		{"suburbs", []boundary.Area{area("4"), area("9")}, true, "osmbase locate --lat LAT --lon LON"},
		{"a state and a city", []boundary.Area{area("4"), area("city")}, false, "osmbase locate --lat LAT --lon LON"},
		{"a country", []boundary.Area{area("2"), area("4")}, false, "osmbase locate --country-from osm --lat LAT --lon LON"},
		{"states alone", []boundary.Area{area("4")}, false, ""},
	} {
		if got := nextLookup(tc.areas, tc.local); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestBoundaries_ASizeIsRoundedBeforeItsPrecisionIsChosen(t *testing.T) {
	for km, want := range map[float64]string{9.94: "9.9 km²", 9.97: "10 km²", 10.2: "10 km²", 2.14: "2.1 km²", 362.4: "362 km²"} {
		if got := humanKm2(km); got != want {
			t.Errorf("humanKm2(%v) = %q, want %q", km, got, want)
		}
	}
}
