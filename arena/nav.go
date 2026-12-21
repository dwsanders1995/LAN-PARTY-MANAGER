package arena

import (
	"container/heap"
	"math"
)

// navNode is a spot a bot can stand on. Links are one-way: dropping off a
// ledge or riding a pad can't be walked back.
type navNode struct {
	Pos   Vec
	Links []int
	Pad   bool // standing here launches the bot
}

type navGraph struct {
	Nodes []navNode
}

// buildNav lays a grid of nodes on every surface a player fits on, links
// neighbors that can be walked between, and adds pad flights.
func buildNav(L *Level) *navGraph {
	g := &navGraph{}
	const step = 2.0
	// The grid sits half a meter off whole numbers so its lines never fall
	// on a box edge or a stair step.
	const reach = 60.0 * MapScale
	for x := -reach + 1.5; x <= reach; x += step {
		for z := -reach + 1.5; z <= reach; z += step {
			var tops []float64
			for i := range L.Boxes {
				b := &L.Boxes[i]
				if x > b.Min.X && x < b.Max.X && z > b.Min.Z && z < b.Max.Z {
					tops = append(tops, b.Max.Y)
				}
			}
			for _, y := range tops {
				p := Vec{x, y + 0.01, z}
				if !L.blocked(p) && L.supportBelow(x, z, y) == y {
					g.Nodes = append(g.Nodes, navNode{Pos: Vec{x, y, z}})
				}
			}
		}
	}
	for _, p := range L.Pads {
		g.Nodes = append(g.Nodes, navNode{Pos: p.Pos, Pad: true})
	}
	for i := range g.Nodes {
		a := &g.Nodes[i]
		if a.Pad {
			// a pad only leads to where it throws you
			best, bd := -1, math.MaxFloat64
			for j := range g.Nodes {
				for _, p := range L.Pads {
					if p.Pos == a.Pos {
						if d := g.Nodes[j].Pos.Dist(p.Target); d < bd && !g.Nodes[j].Pad {
							best, bd = j, d
						}
					}
				}
			}
			if best >= 0 {
				a.Links = append(a.Links, best)
			}
			continue
		}
		for j := range g.Nodes {
			if i == j {
				continue
			}
			b := g.Nodes[j].Pos
			if a.Pos.FlatDist(b) > step*1.5+0.01 && !(g.Nodes[j].Pad && a.Pos.FlatDist(b) < 3.2) {
				continue
			}
			if walkable(L, a.Pos, b) {
				a.Links = append(a.Links, j)
			}
		}
	}
	return g
}

// walkable reports whether a player can walk (or drop) from a to b in a
// straight line: every rise along the way is a step, there is room to stand,
// and the path ends at b's height.
func walkable(L *Level, a, b Vec) bool {
	dist := a.FlatDist(b)
	n := int(math.Ceil(dist / 0.25))
	y := a.Y
	for i := 1; i <= n; i++ {
		t := float64(i) / float64(n)
		x := a.X + (b.X-a.X)*t
		z := a.Z + (b.Z-a.Z)*t
		h := L.supportBelow(x, z, y)
		if h < -1e8 {
			return false
		}
		// test the room a step higher, as a player's front edge is
		// already over the next stair here and steps up onto it
		if L.blocked(Vec{x, h + StepHeight + 0.01, z}) {
			return false
		}
		y = h
	}
	return math.Abs(y-b.Y) < 0.05
}

func (g *navGraph) nearest(p Vec) int {
	best, bd := -1, math.MaxFloat64
	for i, n := range g.Nodes {
		if n.Pad {
			continue
		}
		d := n.Pos.FlatDist(p) + math.Abs(n.Pos.Y-p.Y)*3
		if d < bd {
			best, bd = i, d
		}
	}
	return best
}

type pqItem struct {
	node int
	f    float64
}
type pq []pqItem

func (q pq) Len() int           { return len(q) }
func (q pq) Less(i, j int) bool { return q[i].f < q[j].f }
func (q pq) Swap(i, j int)      { q[i], q[j] = q[j], q[i] }
func (q *pq) Push(x any)        { *q = append(*q, x.(pqItem)) }
func (q *pq) Pop() any          { o := *q; it := o[len(o)-1]; *q = o[:len(o)-1]; return it }

// path finds the shortest node path from a to b with A*. It returns nil when
// b can't be reached.
func (g *navGraph) path(a, b int) []int {
	if a < 0 || b < 0 {
		return nil
	}
	cost := map[int]float64{a: 0}
	from := map[int]int{}
	q := &pq{{a, 0}}
	for q.Len() > 0 {
		cur := heap.Pop(q).(pqItem).node
		if cur == b {
			var out []int
			for n := b; n != a; n = from[n] {
				out = append(out, n)
			}
			for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
				out[i], out[j] = out[j], out[i]
			}
			return out
		}
		for _, nb := range g.Nodes[cur].Links {
			c := cost[cur] + g.Nodes[cur].Pos.Dist(g.Nodes[nb].Pos)
			if old, ok := cost[nb]; !ok || c < old {
				cost[nb] = c
				from[nb] = cur
				heap.Push(q, pqItem{nb, c + g.Nodes[nb].Pos.Dist(g.Nodes[b].Pos)})
			}
		}
	}
	return nil
}
