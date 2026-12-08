package rtstruct

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

// A lattice point (x, y) is the corner shared by the pixels (rows y-1 and y,
// columns x-1 and x): the upper left corner of the pixel in row y and column
// x. A pixel's center is at the integer coordinates (column, row), so the
// corner of lattice point (x, y) is at (x-0.5, y-0.5) in them.
type lattice [2]int

// The four directions of an edge, in the order of a clockwise turn on a
// picture whose rows grow downwards: a right turn from direction d is d+1.
var dirs = [4]lattice{{1, 0}, {0, 1}, {-1, 0}, {0, -1}}

// traced is a closed boundary of the set pixels of a plane: the outer
// boundary of a region, or the boundary of a hole in it.
type traced struct {
	pts []lattice
	// area is twice the signed area in pixel units: positive for the outer
	// boundary of a region, negative for a hole.
	area int
}

// traceLoops follows the pixel edges that separate set pixels from the others
// and returns every closed boundary, each with the set pixels on its right.
//
// Where two set pixels touch only at a corner the boundary turns towards the
// pixel it is following, so pixels that touch at a corner are two regions
// whose boundaries meet at one lattice point, and every boundary is a simple
// loop (no lattice point twice). Even-odd filling gives the same pixels either
// way; the choice keeps each polygon simple.
func traceLoops(mask []byte, rows, cols int) []traced {
	w := cols + 1
	outs := make([]uint8, (rows+1)*w)
	set := func(i, j int) bool { return i >= 0 && i < rows && j >= 0 && j < cols && mask[i*cols+j] != 0 }
	for i := 0; i < rows; i++ {
		for j := 0; j < cols; j++ {
			if mask[i*cols+j] == 0 {
				continue
			}
			if !set(i-1, j) {
				outs[i*w+j] |= 1 << 0 // top edge, rightwards
			}
			if !set(i, j+1) {
				outs[i*w+j+1] |= 1 << 1 // right edge, downwards
			}
			if !set(i+1, j) {
				outs[(i+1)*w+j+1] |= 1 << 2 // bottom edge, leftwards
			}
			if !set(i, j-1) {
				outs[(i+1)*w+j] |= 1 << 3 // left edge, upwards
			}
		}
	}
	seen := make([]uint8, len(outs))
	var loops []traced
	for v := range outs {
		for d := 0; d < 4; d++ {
			if outs[v]&(1<<d) == 0 || seen[v]&(1<<d) != 0 {
				continue
			}
			var l traced
			cur, dir := v, d
			for {
				seen[cur] |= 1 << dir
				l.pts = append(l.pts, lattice{cur % w, cur / w})
				next := cur + dirs[dir][1]*w + dirs[dir][0]
				nd := -1
				for _, turn := range [3]int{1, 0, 3} { // right, straight, left
					if c := (dir + turn) % 4; outs[next]&(1<<c) != 0 {
						nd = c
						break
					}
				}
				cur, dir = next, nd
				if cur == v && dir == d {
					break
				}
			}
			l.area = shoelace(l.pts)
			loops = append(loops, l)
		}
	}
	return loops
}

func shoelace(p []lattice) int {
	s := 0
	for i := range p {
		j := (i + 1) % len(p)
		s += p[i][0]*p[j][1] - p[j][0]*p[i][1]
	}
	return s
}

// uniform reports whether the four pixels around lattice point (x, y) are all
// set or all clear, so that no boundary edge meets it.
func uniform(mask []byte, rows, cols, x, y int) bool {
	at := func(i, j int) byte {
		if i < 0 || i >= rows || j < 0 || j >= cols {
			return 0
		}
		return mask[i*cols+j]
	}
	a := at(y-1, x-1) != 0
	return (at(y-1, x) != 0) == a && (at(y, x-1) != 0) == a && (at(y, x) != 0) == a
}

// keyhole joins every hole to the boundary that encloses it by a cut of no
// width along the lattice lines, and returns one closed ring per region
// (outer boundary, holes joined to it). A cut starts at the hole's leftmost
// lattice point and runs left along the line y = const to the nearest lattice
// point that a boundary meets; no pixel center is on it, and it is walked in
// both directions, so even-odd filling is unchanged.
func keyhole(loops []traced, mask []byte, rows, cols int) ([][]lattice, error) {
	w := cols + 1
	owners := map[int][]int{}
	for i, l := range loops {
		for _, p := range l.pts {
			owners[p[1]*w+p[0]] = append(owners[p[1]*w+p[0]], i)
		}
	}
	rings := make([][]lattice, len(loops))
	parent := make([]int, len(loops))
	hasOuter := make([]bool, len(loops))
	var holes []int
	for i, l := range loops {
		rings[i] = l.pts
		parent[i] = i
		if l.area > 0 {
			hasOuter[i] = true
		} else {
			holes = append(holes, i)
		}
	}
	find := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	leftmost := func(p []lattice) lattice {
		best := p[0]
		for _, q := range p[1:] {
			if q[0] < best[0] || (q[0] == best[0] && q[1] < best[1]) {
				best = q
			}
		}
		return best
	}
	sort.SliceStable(holes, func(a, b int) bool {
		pa, pb := leftmost(loops[holes[a]].pts), leftmost(loops[holes[b]].pts)
		if pa[0] != pb[0] {
			return pa[0] < pb[0]
		}
		return pa[1] < pb[1]
	})
	for _, h := range holes {
		r := find(h)
		if hasOuter[r] {
			continue
		}
		v := leftmost(rings[r])
		target, at := -1, v
		for _, o := range owners[v[1]*w+v[0]] {
			if find(o) != r {
				target = find(o)
				break
			}
		}
		if target < 0 {
			x := v[0] - 1
			for ; x >= 0 && uniform(mask, rows, cols, x, v[1]); x-- {
			}
			if x < 0 {
				return nil, fmt.Errorf("no boundary to the left of the hole at lattice point (%d, %d)", v[0], v[1])
			}
			at = lattice{x, v[1]}
			for _, o := range owners[at[1]*w+at[0]] {
				if find(o) != r {
					target = find(o)
					break
				}
			}
			if target < 0 {
				return nil, fmt.Errorf("lattice point (%d, %d) is on no boundary", at[0], at[1])
			}
		}
		rings[target] = splice(rings[target], rings[r], at, v)
		parent[r] = target
		rings[r] = nil
		hasOuter[target] = hasOuter[target] || hasOuter[r]
	}
	var out [][]lattice
	for i := range rings {
		if find(i) != i {
			continue
		}
		if !hasOuter[i] {
			return nil, errors.New("a hole could not be joined to the region around it")
		}
		out = append(out, rings[i])
	}
	return out, nil
}

// splice inserts the closed ring hole, entered at its point v, into ring at
// the point at: ring up to at, the cut to v, the hole from v round to v, the cut
// back to at, and the rest of ring. When at is v the cuts have no length.
func splice(ring, hole []lattice, at, v lattice) []lattice {
	p := indexOf(ring, at)
	h := indexOf(hole, v)
	out := make([]lattice, 0, len(ring)+len(hole)+3)
	out = append(out, ring[:p+1]...)
	if at != v {
		out = append(out, v)
	}
	for k := 1; k <= len(hole); k++ {
		out = append(out, hole[(h+k)%len(hole)]) // ends on v
	}
	if at != v {
		out = append(out, at)
	}
	out = append(out, ring[p+1:]...)
	return out
}

func indexOf(p []lattice, q lattice) int {
	for i := range p {
		if p[i] == q {
			return i
		}
	}
	return 0
}

// dropCollinear removes the points of a closed ring that lie on a straight
// line between their neighbors and keep the direction, which changes nothing
// of the polygon. A point where the ring turns back on itself stays.
func dropCollinear(p []lattice) []lattice {
	for {
		out := make([]lattice, 0, len(p))
		n := len(p)
		for i := range p {
			a, b, c := p[(i+n-1)%n], p[i], p[(i+1)%n]
			cross := (b[0]-a[0])*(c[1]-b[1]) - (b[1]-a[1])*(c[0]-b[0])
			dot := (b[0]-a[0])*(c[0]-b[0]) + (b[1]-a[1])*(c[1]-b[1])
			if cross == 0 && dot > 0 {
				continue
			}
			out = append(out, b)
		}
		if len(out) == len(p) || len(out) < 3 {
			return out
		}
		p = out
	}
}

// simplify is the Douglas-Peucker reduction of a closed ring of points in
// millimeters, keeping the point farthest from the first and splitting there.
func simplify(p [][2]float64, tol float64) [][2]float64 {
	if len(p) < 4 || tol <= 0 {
		return p
	}
	far, best := 0, -1.0
	for i, q := range p {
		if d := math.Hypot(q[0]-p[0][0], q[1]-p[0][1]); d > best {
			far, best = i, d
		}
	}
	keep := make([]bool, len(p))
	keep[0], keep[far] = true, true
	var rec func(a, b int)
	rec = func(a, b int) { // the points strictly between a and b, going round
		n := len(p)
		worst, at := -1.0, -1
		for i := (a + 1) % n; i != b; i = (i + 1) % n {
			if d := segDistance(p[i], p[a], p[b]); d > worst {
				worst, at = d, i
			}
		}
		if worst > tol {
			keep[at] = true
			rec(a, at)
			rec(at, b)
		}
	}
	rec(0, far)
	rec(far, 0)
	var out [][2]float64
	for i, k := range keep {
		if k {
			out = append(out, p[i])
		}
	}
	return out
}

func segDistance(p, a, b [2]float64) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	l := dx*dx + dy*dy
	if l == 0 {
		return math.Hypot(p[0]-a[0], p[1]-a[1])
	}
	t := math.Max(0, math.Min(1, ((p[0]-a[0])*dx+(p[1]-a[1])*dy)/l))
	return math.Hypot(p[0]-(a[0]+t*dx), p[1]-(a[1]+t*dy))
}
