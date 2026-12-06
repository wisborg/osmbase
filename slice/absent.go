package slice

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
)

// absentFileName is the overview tiles a source's archive was asked for and
// does not hold, kept beside its manifest.
const absentFileName = "absent.json"

// absentRecord is absent.json: the tiles, as z, x and y.
type absentRecord struct {
	Tiles [][3]uint32 `json:"tiles"`
}

// Absent reports whether the archive this source was filled from was asked
// for the overview tile t and holds none: open ocean, most often, which an
// elevation archive leaves out.
//
// It is the overview's counterpart to a complete cell. A cell's cell.json
// vouches for every tile in it, those not on disk because there are none to
// have; the overview has no such file, and a tile left out of it was, without
// this, missing for ever -- every measure found it short, and every render
// offered a fetch that went to the host and came back with nothing. Has is
// untouched: a renderer asking for the tile still finds none, which is the
// truth.
//
// A tile below the cell zoom is never absent here: its cell answers for it.
func (s *Source) Absent(t TileRef) bool {
	if t.Z >= s.store.cellZoom {
		return false
	}
	set, err := s.absentSet()
	return err == nil && set[t]
}

// absentSet is the source's absent tiles, read from disk the first time it
// is asked for. A record that cannot be read counts as none, so the worst a
// damaged file can do is ask the archive again.
func (s *Source) absentSet() (map[TileRef]bool, error) {
	s.amu.Lock()
	defer s.amu.Unlock()
	if s.absent != nil {
		return s.absent, nil
	}
	s.absent = map[TileRef]bool{}
	var r absentRecord
	if err := readJSON(filepath.Join(s.sourceDir(), absentFileName), &r); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return s.absent, nil
		}
		return s.absent, err
	}
	for _, t := range r.Tiles {
		if t[0] < uint32(s.store.cellZoom) {
			s.absent[TileRef{Z: uint8(t[0]), X: t[1], Y: t[2]}] = true
		}
	}
	return s.absent, nil
}

// RecordAbsent records overview tiles the archive this source is filled
// from does not hold, for Absent to answer from then on: a plan that finds
// them missing from the archive's index says so here, since a fetch with
// nothing else to bring would never ask the archive for them. Tiles at or
// below the cell zoom are left out -- their cells answer for them -- and
// the record is written only when it grows.
func (s *Source) RecordAbsent(refs []TileRef) error {
	refs = slices.DeleteFunc(slices.Clone(refs), func(r TileRef) bool { return r.Z >= s.store.cellZoom })
	if len(refs) == 0 {
		return nil
	}
	set, _ := s.absentSet()
	s.amu.Lock()
	defer s.amu.Unlock()
	grew := false
	for _, r := range refs {
		if !set[r] {
			set[r] = true
			grew = true
		}
	}
	if !grew {
		return nil
	}
	rec := absentRecord{Tiles: make([][3]uint32, 0, len(set))}
	for r := range set {
		rec.Tiles = append(rec.Tiles, [3]uint32{uint32(r.Z), r.X, r.Y})
	}
	slices.SortFunc(rec.Tiles, func(a, b [3]uint32) int { return slices.Compare(a[:], b[:]) })
	if err := writeJSON(filepath.Join(s.sourceDir(), absentFileName), rec); err != nil {
		return fmt.Errorf("slice: recording the tiles source %s's archive does not hold: %w", s.id, err)
	}
	return nil
}
