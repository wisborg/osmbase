package main

import (
	"flag"
	"fmt"
	"strings"

	"github.com/wisborg/osmbase/boundary"
	osmlocate "github.com/wisborg/osmbase/locate"
	"github.com/wisborg/osmbase/slice"
)

// placeFlags are --place and --place-level, which render and fetch share.
type placeFlags struct {
	name  string
	level string
}

func (p *placeFlags) bind(fs *flag.FlagSet) {
	fs.StringVar(&p.name, "place", "", "a place by name, instead of a coordinate: \"Denmark\", \"DK\", \"Hornsby\", "+
		"or \"Newcastle, Australia\" to say which of several; countries and regions come from the Natural Earth "+
		"outlines in the store, and councils and suburbs from any \"osmbase boundaries --osm\" files there, so "+
		"nothing is sent anywhere to look it up")
	fs.StringVar(&p.level, "place-level", "", "narrow --place to one level: country, region, or local -- the areas "+
		"below a region, from the OpenStreetMap boundary files")
}

// resolvePlace turns --place into the one area it means.
//
// Resolved from the store's own boundary files and nothing else. A geocoding
// service would answer more names, and it would also be told where the user
// is going -- the same leak this program refuses for tiles, arrived at by the
// back door.
//
// Exactly one match is used. More than one is refused with every candidate
// listed and a way to say which, because the first match is a guess and a
// map of the wrong Luxembourg looks exactly like a map of the right one. A
// name that only begins a place's name is offered and never taken.
func (p placeFlags) resolve(root string) (boundary.Candidate, error) {
	var levels []osmlocate.Level
	switch p.level {
	case "":
	case "country":
		levels = []osmlocate.Level{osmlocate.Country}
	case "region":
		levels = []osmlocate.Level{osmlocate.Region}
	case "local":
		levels = []osmlocate.Level{osmlocate.Locality}
	default:
		return boundary.Candidate{}, usageErrorf("--place-level %q is not one this command knows; it has country, region and local", p.level)
	}
	if strings.TrimSpace(p.name) == "" {
		return boundary.Candidate{}, usageErrorf("--place was given no name")
	}

	src := boundary.Open(root, "")
	points, err := storedPlacePoints(root)
	if err != nil {
		return boundary.Candidate{}, err
	}
	// HasDerived and not Covers(Locality): a file of states alone answers no
	// level below a region, but its names can still be looked up.
	if !src.Covers(osmlocate.Country) && !src.Covers(osmlocate.Region) && !src.HasDerived() && len(points) == 0 {
		return boundary.Candidate{}, fmt.Errorf("--place looks names up in the boundaries in the store, and %s has none; run \"osmbase boundaries --store %s\" first, once -- it downloads the world's countries and regions",
			root, root)
	}
	exact, near := src.FindAll(p.name, points, levels...)

	switch {
	case len(exact) == 1:
		return exact[0], nil
	case len(exact) > 1:
		return boundary.Candidate{}, usageErrorf("%q is %d places:\n%s\nsay which, for example %s",
			p.name, len(exact), listCandidates(exact), howToNarrow(p, exact))
	case len(near) > 0:
		return boundary.Candidate{}, usageErrorf("no place is named %q exactly; did you mean\n%s\nNothing was drawn: the %s you mean may be one the store's boundaries do not hold.%s",
			p.name, listCandidates(near), strings.TrimSpace(strings.SplitN(p.name, ",", 2)[0]), localHint(src)+townHint)
	}
	return boundary.Candidate{}, usageErrorf("no place in %s is named %q. Countries and regions are Natural Earth's names, in English, or ISO codes like DK and DNK; councils and suburbs are OpenStreetMap's local names.%s%s",
		root, p.name, localHint(src), townHint)
}

// maxPlaceTiles bounds how many tiles a name lookup reads for place points.
// Zoom 10 is where towns are marked, and 4,096 tiles of it is a continent;
// a store holding more has been filled for more ground than one lookup should
// walk, and what it read is searched.
const maxPlaceTiles = 4096

// storedPlacePoints reads the towns and cities the store's tiles mark with a
// point, from every archive in it. A store with no map has none, which is not
// an error: the boundary files may still answer.
func storedPlacePoints(root string) ([]osmlocate.PlacePoint, error) {
	st, err := slice.Open(root)
	if err != nil {
		return nil, nil
	}
	sources, err := st.Sources()
	if err != nil {
		return nil, err
	}
	var out []osmlocate.PlacePoint
	for _, m := range sources {
		src, err := st.Source(m.ID)
		if err != nil {
			return nil, err
		}
		refs, _, err := src.TilesAt(osmlocate.LocalityZoom(), maxPlaceTiles)
		if err != nil {
			return nil, err
		}
		tiles := make([]osmlocate.Tile, len(refs))
		for i, r := range refs {
			tiles[i] = osmlocate.Tile{Z: r.Z, X: r.X, Y: r.Y}
		}
		pts, err := osmlocate.PlacePoints(src, tiles)
		if err != nil {
			return nil, fmt.Errorf("reading place names from the store at %s: %w", root, err)
		}
		out = append(out, pts...)
	}
	return out, nil
}

// townHint says where towns come from, because the answer explains most
// misses: a town that is only a point is read from the map tiles the store
// holds, so Aarhus is not found in a store filled around Horsens.
const townHint = " Towns and cities are read from the map tiles the store holds, so only where it has been filled; \"osmbase fetch --place\" with the country or region fills it, and --bbox or --lat/--lon reach any place meanwhile."

// localHint says how to find towns and suburbs, when the store has none.
func localHint(src *boundary.Source) string {
	if src.Covers(osmlocate.Locality) {
		return ""
	}
	return " This store holds no councils or suburbs: \"osmbase boundaries --osm EXTRACT\" builds them for a region, and --bbox or --lat/--lon reach any place meanwhile."
}

// listCandidates prints candidates one to a line, at most a screenful.
func listCandidates(cs []boundary.Candidate) string {
	const most = 12
	var b strings.Builder
	for i, c := range cs {
		if i == most {
			fmt.Fprintf(&b, "  ... and %d more\n", len(cs)-most)
			break
		}
		fmt.Fprintf(&b, "  %s\n", safeForTerminal(c.Describe()))
	}
	return strings.TrimRight(b.String(), "\n")
}

// howToNarrow suggests a flag that would pick out one of the candidates,
// built from the candidates themselves so the suggestion is one that works.
func howToNarrow(p placeFlags, cs []boundary.Candidate) string {
	var hints []string
	name, _, _ := strings.Cut(p.name, ",")
	name = strings.TrimSpace(name)
	for _, c := range cs {
		// The nearest thing it is in, which is the most distinguishing and
		// is always one of the names the qualifier is matched against. The
		// whole In would be read as one qualifier and match nothing.
		if within, _, _ := strings.Cut(c.In, ","); within != "" {
			hints = append(hints, fmt.Sprintf("--place %q", name+", "+strings.TrimSpace(within)))
			break
		}
	}
	levels := map[osmlocate.Level]int{}
	for _, c := range cs {
		levels[c.Level]++
	}
	if p.level == "" {
		for _, l := range []struct {
			level osmlocate.Level
			flag  string
		}{{osmlocate.Country, "country"}, {osmlocate.Region, "region"}, {osmlocate.Locality, "local"}} {
			if levels[l.level] == 1 {
				hints = append(hints, "--place-level "+l.flag)
				break
			}
		}
	}
	if len(hints) == 0 {
		return "--bbox with the corners of the one you mean"
	}
	return strings.Join(hints, " or ")
}

// placeBounds is a candidate's extent in the form fetch and render take.
func placeBounds(c boundary.Candidate) slice.Bounds {
	return slice.Bounds{West: c.Extent.West, South: c.Extent.South, East: c.Extent.East, North: c.Extent.North}
}

// placeReport is the line a command prints about the place it resolved,
// saying what of it is shown.
func placeReport(c boundary.Candidate) string {
	return safeForTerminal(c.Describe()) + partsNote(c)
}

// partsNote says how much of an area a map of it holds, when not all of it:
// a map of France without Guiana should not claim to be all of France.
func partsNote(c boundary.Candidate) string {
	if c.Shown >= c.Parts {
		return ""
	}
	return fmt.Sprintf("; %d of its %d parts -- the rest are too far from the main one to share a map with it", c.Shown, c.Parts)
}
