package slice_test

import (
	"context"
	"testing"

	"github.com/wisborg/osmbase/mercator"
	"github.com/wisborg/osmbase/slice"
)

// tileBoundsInside is the ground one tile covers, shrunk a hair so rounding at its
// edges does not reach the neighbours.
func tileBoundsInside(t *testing.T, z uint8, x, y uint32) slice.Bounds {
	t.Helper()
	w, s, e, n, err := mercator.TileBounds(z, x, y)
	if err != nil {
		t.Fatal(err)
	}
	d := (e - w) * 1e-6
	return slice.Bounds{West: w + d, South: s + d, East: e - d, North: n - d}
}

// A complete cell holds every tile beneath it at the zooms it was fetched
// over, and none at a zoom it was not -- which is the question a render at
// that zoom is asking.
func TestHeldAtCountsACompleteCellAtItsZooms(t *testing.T) {
	st, src, _ := filled(t)
	b := tileBoundsInside(t, st.CellZoom(), testCell.X, testCell.Y)
	for _, tc := range []struct {
		zoom         uint8
		held, wanted int
	}{
		{12, 1, 1},
		{13, 4, 4},
		{14, 16, 16},
		{15, 0, 64}, // below the range the cell was fetched over
	} {
		held, wanted, err := src.HeldAt(b, tc.zoom)
		if err != nil {
			t.Fatal(err)
		}
		if held != tc.held || wanted != tc.wanted {
			t.Errorf("zoom %d: %d of %d held, want %d of %d", tc.zoom, held, wanted, tc.held, tc.wanted)
		}
	}
}

// A tile the archive did not have is not missing from a complete cell.
// Counting files instead would call every stretch of open ocean missing, and
// a render over it would offer to download it on every run, for ever.
func TestHeldAtCountsATileTheArchiveLackedAsHeld(t *testing.T) {
	st := newStore(t, slice.Config{})
	tiles := pyramid(t, testCell, st.CellZoom(), testZooms)
	var gone slice.TileRef
	for ref := range tiles {
		if ref.Z == 14 {
			gone = ref
			break
		}
	}
	delete(tiles, gone)
	r := archive(t, tiles)
	src := addSource(t, st, r, "archive.pmtiles")
	if _, err := src.Fill(context.Background(), r, testCell, testZooms); err != nil {
		t.Fatal(err)
	}
	if src.Has(gone) {
		t.Fatal("precondition: the tile the archive lacked is on disk")
	}
	held, wanted, err := src.HeldAt(tileBoundsInside(t, st.CellZoom(), testCell.X, testCell.Y), 14)
	if err != nil {
		t.Fatal(err)
	}
	if held != wanted {
		t.Errorf("%d of %d held; the tile the archive lacked was counted as missing", held, wanted)
	}
}

// Above the cell zoom there is no cell, and a tile is held when it is on
// disk. A country-sized view is all tiles like this.
func TestHeldAtCountsOverviewTilesOnDisk(t *testing.T) {
	st := newStore(t, slice.Config{})
	anc := slice.TileRef{Z: 10, X: testCell.X >> 2, Y: testCell.Y >> 2}
	r := archive(t, map[slice.TileRef][]byte{anc: []byte("overview tile")})
	src := addSource(t, st, r, "archive.pmtiles")
	if _, err := src.FillOverview(context.Background(), r, []slice.TileRef{anc}); err != nil {
		t.Fatal(err)
	}
	b := tileBoundsInside(t, 10, anc.X, anc.Y)
	if held, wanted, _ := src.HeldAt(b, 10); held != 1 || wanted != 1 {
		t.Errorf("zoom 10: %d of %d held, want 1 of 1", held, wanted)
	}
	if held, wanted, _ := src.HeldAt(b, 11); held != 0 || wanted != 4 {
		t.Errorf("zoom 11: %d of %d held, want 0 of 4", held, wanted)
	}
}

// TilesAt lists what is on disk at one zoom, from the overview above the cell
// zoom and from every cell at or below it, and stops at the limit.
func TestTilesAtListsWhatIsOnDisk(t *testing.T) {
	_, src, tiles := filled(t)
	for _, zoom := range []uint8{12, 13, 14} {
		want := 0
		for ref := range tiles {
			if ref.Z == zoom {
				want++
			}
		}
		got, more, err := src.TilesAt(zoom, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != want || more {
			t.Errorf("zoom %d: listed %d (more %v), want %d", zoom, len(got), more, want)
		}
		for _, r := range got {
			if !src.Has(r) || r.Z != zoom {
				t.Errorf("listed %v, which is not a tile the store holds at zoom %d", r, zoom)
			}
		}
	}
	if got, more, _ := src.TilesAt(14, 3); len(got) != 3 || !more {
		t.Errorf("with a limit of 3: %d listed, more %v", len(got), more)
	}
	if got, _, err := src.TilesAt(9, 10); err != nil || len(got) != 0 {
		t.Errorf("an overview zoom with nothing on disk: %v %v", got, err)
	}

	st := newStore(t, slice.Config{})
	anc := slice.TileRef{Z: 10, X: 5, Y: 7}
	r := archive(t, map[slice.TileRef][]byte{anc: []byte("x")})
	ov := addSource(t, st, r, "o.pmtiles")
	if _, err := ov.FillOverview(context.Background(), r, []slice.TileRef{anc}); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := ov.TilesAt(10, 10); len(got) != 1 || got[0] != anc {
		t.Errorf("overview listing = %v, want %v", got, anc)
	}
}

// A cell an archive has nothing deeper for is held at the zooms Exhaust
// vouches for, without a tile more on disk; Exhaust never shortens what a
// cell records, and vouches for nothing where no fetch finished.
func TestExhaustRecordsACellAsHeldDeeper(t *testing.T) {
	st, src, _ := filled(t)
	b := tileBoundsInside(t, st.CellZoom(), testCell.X, testCell.Y)
	if err := src.Exhaust(testCell, 16); err != nil {
		t.Fatal(err)
	}
	for _, z := range []uint8{14, 15, 16} {
		if held, wanted, _ := src.HeldAt(b, z); held != wanted {
			t.Errorf("zoom %d after Exhaust: %d of %d held", z, held, wanted)
		}
	}
	if held, wanted, _ := src.HeldAt(b, 17); held != 0 {
		t.Errorf("zoom 17, past what was vouched for: %d of %d held", held, wanted)
	}
	if err := src.Exhaust(testCell, 13); err != nil {
		t.Fatal(err)
	}
	if held, wanted, _ := src.HeldAt(b, 16); held != wanted {
		t.Errorf("a shallower Exhaust shortened the cell: zoom 16 %d of %d held", held, wanted)
	}

	next := slice.Cell{X: testCell.X + 1, Y: testCell.Y}
	if err := src.Exhaust(next, 16); err != nil {
		t.Fatal(err)
	}
	if _, complete, _ := src.Cell(next); complete {
		t.Error("Exhaust made a complete cell where nothing was fetched")
	}
}

// An overview tile the archive was asked for and does not hold -- open
// ocean, to an elevation archive -- counts as held from then on, in a store
// opened afresh as much as in the one that filled it; it is still not a tile
// to draw. Without that, every measure of a world map found the ocean short,
// and every render offered a fetch that came back with nothing.
func TestHeldAtCountsAnOverviewTileTheArchiveLackedAsHeld(t *testing.T) {
	st := newStore(t, slice.Config{})
	anc := slice.TileRef{Z: 10, X: testCell.X >> 2, Y: testCell.Y >> 2}
	kids := []slice.TileRef{
		{Z: 11, X: anc.X * 2, Y: anc.Y * 2}, {Z: 11, X: anc.X*2 + 1, Y: anc.Y * 2},
		{Z: 11, X: anc.X * 2, Y: anc.Y*2 + 1}, {Z: 11, X: anc.X*2 + 1, Y: anc.Y*2 + 1},
	}
	r := archive(t, map[slice.TileRef][]byte{kids[0]: []byte("land")})
	src := addSource(t, st, r, "archive.pmtiles")
	b := tileBoundsInside(t, 10, anc.X, anc.Y)
	if held, wanted, _ := src.HeldAt(b, 11); held != 0 || wanted != 4 {
		t.Fatalf("before the fill: %d of %d held, want 0 of 4", held, wanted)
	}
	f, err := src.FillOverview(context.Background(), r, kids)
	if err != nil {
		t.Fatal(err)
	}
	if f.Written != 1 || f.Absent != 3 {
		t.Errorf("wrote %d and found %d absent; want 1 and 3", f.Written, f.Absent)
	}
	if held, wanted, _ := src.HeldAt(b, 11); held != 4 || wanted != 4 {
		t.Errorf("after the fill: %d of %d held, want 4 of 4", held, wanted)
	}
	if !src.Absent(kids[1]) || src.Absent(kids[0]) || src.Has(kids[1]) {
		t.Errorf("absent %v and %v, on disk %v; want the ocean absent and not on disk, the land not absent",
			src.Absent(kids[1]), src.Absent(kids[0]), src.Has(kids[1]))
	}
	if _, ok, _ := src.Tile(kids[1].Z, kids[1].X, kids[1].Y); ok {
		t.Error("an absent tile is served")
	}

	again, err := slice.Open(st.Root())
	if err != nil {
		t.Fatal(err)
	}
	src2, err := again.Source(src.ID())
	if err != nil {
		t.Fatal(err)
	}
	if held, wanted, _ := src2.HeldAt(b, 11); held != 4 || wanted != 4 {
		t.Errorf("opened afresh: %d of %d held, want 4 of 4", held, wanted)
	}
	cov, err := src2.Coverage(tileBoundsInside(t, st.CellZoom(), testCell.X, testCell.Y))
	if err != nil {
		t.Fatal(err)
	}
	if cov.OverviewHeld != cov.OverviewWanted {
		t.Errorf("coverage: %d of %d overview tiles held", cov.OverviewHeld, cov.OverviewWanted)
	}
}
