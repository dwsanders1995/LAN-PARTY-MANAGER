package arena

// TestChamber is an Aperture-style enrichment lab: a white paneled hall with
// a sunken floor round a raised dais, catwalks along the east and west
// walls, glass observation galleries at the north and south ends joined to
// the catwalks by corner decks, and blue and orange faith plates that fling
// players up onto the decks. The west half carries the blue accents, the
// east half the orange ones.
//
// Floor heights, each a half-meter step from the next: the sunken floor and
// the north and south ends at -0.5, the ring round the sunken floor at 0,
// the side floors at 0.5, the dais at 1.5 and the decks at 4.5.
func TestChamber() *Level {
	const W, H = 24.0, 11.0
	L := &Level{Key: "testchamber", Name: "Test Chamber", Theme: "aperture", Bounds: W, WallTop: H}
	add := func(b Box) { L.Boxes = append(L.Boxes, b) }
	span := func(a, b float64) (float64, float64) { return min(a, b), max(a, b) }

	add(box(-W-1, -1.5, -W-1, W+1, -0.5, W+1, "floor"))
	add(box(-W-1, -0.5, -W-1, W+1, H, -W, "wall"))
	add(box(-W-1, -0.5, W, W+1, H, W+1, "wall"))
	add(box(-W-1, -0.5, -W, -W, H, W, "wall"))
	add(box(W, -0.5, -W, W+1, H, W, "wall"))
	add(box(-W-1, H, -W-1, W+1, H+0.6, W+1, "ceiling"))

	// ring walkway round the sunken floor
	add(box(-16, -0.5, -16, 16, 0, -12, "floor"))
	add(box(-16, -0.5, 12, 16, 0, 16, "floor"))
	add(box(-16, -0.5, -12, -12, 0, 12, "floor"))
	add(box(12, -0.5, -12, 16, 0, 12, "floor"))
	// the dais, with steps up from the sunken floor on its east and west sides
	add(box(-6, -0.5, -6, 6, 1.5, 6, "floor"))
	for i := 0; i < 4; i++ {
		h := 1.5 - 0.5*float64(i)
		add(box(-7-float64(i), -0.5, -2, -6-float64(i), h, 2, "step"))
		add(box(6+float64(i), -0.5, -2, 7+float64(i), h, 2, "step"))
	}
	add(box(-0.6, 1.5, -6.1, 0.6, 3.3, -6, "glow"))
	add(box(-0.6, 1.5, 6, 0.6, 3.3, 6.1, "glow"))

	for _, sx := range []float64{-1, 1} {
		// side floors, one step above the ring
		x0, x1 := span(sx*16, sx*W)
		add(box(x0, -0.5, -W, x1, 0.5, W, "floor"))
		// catwalks along the east and west walls
		x0, x1 = span(sx*19, sx*W)
		add(box(x0, 4, -14, x1, 4.5, 14, "metal"))
		// glass railings on the inner edge, open at the faith plate gap and
		// where the plates throw players back down
		x0, x1 = span(sx*19, sx*19.2)
		add(box(x0, 4.5, -6, x1, 5.5, -3, "glass"))
		add(box(x0, 4.5, 3, x1, 5.5, 6, "glass"))
		for _, z := range []float64{-13, 0, 13} {
			x0, x1 = span(sx*21.4, sx*22)
			add(box(x0, 0.5, z-0.3, x1, 4, z+0.3, "metal")) // supports
		}
		// stairs from the side floor up to the catwalk, on its inner side,
		// climbing out toward the wall and meeting the catwalk at the gap in
		// its glass railing. (The old stairs ran along the wall past the end
		// of the catwalk, rising away from it and under the corner deck.)
		const tread = 0.7
		for i := 0; i < 9; i++ {
			h := 0.5 + 0.5*float64(i) // 0.5 at the bottom, 4.5 at the catwalk
			x0, x1 = span(sx*(19-tread*float64(9-i)), sx*(19-tread*float64(8-i)))
			add(box(x0, -0.5, -2.5, x1, h, 2.5, "step"))
		}

		strip := "blue"
		if sx > 0 {
			strip = "orange"
		}
		x0, x1 = span(sx*(W-0.1), sx*W)
		add(box(x0, 6.2, -W, x1, 6.6, W, strip))
		add(box(x0, 7.4, -W, x1, 8, W, "hull")) // dark panel band, above head height
		// test cubes for cover
		x0, x1 = span(sx*7, sx*9)
		add(box(x0, -0.5, min(sx*14, sx*16), x1, 1.5, max(sx*14, sx*16), "crate"))
		x0, x1 = span(sx*17, sx*18.6)
		add(box(x0, 0.5, 8.5, x1, 2.1, 10.1, "crate")) // clear of the catwalk stairs
	}

	for _, sz := range []float64{-1, 1} {
		// observation gallery with a glass front
		z0, z1 := span(sz*18, sz*W)
		add(box(-17, 4, z0, 17, 4.5, z1, "metal"))
		z0, z1 = span(sz*17.8, sz*18)
		add(box(-17, 4.5, z0, -3, 5.7, z1, "glass"))
		add(box(3, 4.5, z0, 17, 5.7, z1, "glass"))
		for _, x := range []float64{-15, 15} {
			add(box(x-0.3, -0.5, min(sz*21, sz*21.6), x+0.3, 4, max(sz*21, sz*21.6), "metal"))
		}
		strip := "blue"
		if sz > 0 {
			strip = "orange"
		}
		z0, z1 = span(sz*(W-0.1), sz*W)
		add(box(-W, 6.2, z0, W, 6.6, z1, strip))

		for _, sx := range []float64{-1, 1} {
			// corner deck joining the catwalk and the gallery
			x0, x1 := span(sx*17, sx*W)
			z0, z1 := span(sz*14, sz*18)
			add(box(x0, 4, z0, x1, 4.5, z1, "metal"))
		}
		// stairs from the ring up to the gallery, in front of it, climbing
		// toward the gap in its glass front. (The old stairs ran along the
		// end wall underneath the gallery, whose underside left no headroom
		// above the upper steps, and a gallery support stood on them.)
		for i := 0; i < 10; i++ {
			h := 0.5 * float64(i) // 0 at the bottom, 4.5 level with the gallery
			z0, z1 = span(sz*(18-float64(10-i)), sz*(18-float64(9-i)))
			add(box(-3, -0.5, z0, 3, h, z1, "step"))
		}
	}

	// faith plates
	for _, s := range []float64{-1, 1} {
		L.Pads = append(L.Pads,
			padTo(Vec{s * 10, -0.5, s * 9}, Vec{s * 21.5, 4.5, s * 9}, 2.5), // sunken floor to the catwalk
			padTo(Vec{s * 5, 0, s * 13.5}, Vec{s * 5, 4.5, s * 21}, 2.5),    // ring to the gallery
			padTo(Vec{s * 21.5, 4.5, -s * 9}, Vec{s * 3, 1.5, -s * 3}, 2),   // catwalk back down to the dais
		)
	}

	sp := func(x, y, z float64) {
		L.Spawns = append(L.Spawns, Spawn{Vec{x, y, z}, faceCenter(x, z)})
	}
	// on the side floors and end floors just clear of the catwalks and
	// galleries, so players don't spawn under a deck looking at its underside
	sp(-17.5, 0.5, -8)
	sp(17.5, 0.5, 8)
	sp(-17.5, 0.5, 8)
	sp(17.5, 0.5, -8)
	sp(-4, -0.5, -16.8)
	sp(4, -0.5, 16.8)
	sp(4, -0.5, -16.8)
	sp(-4, -0.5, 16.8)
	sp(-10, 4.5, -21)
	sp(10, 4.5, 21)
	sp(-21.5, 4.5, 0)
	sp(21.5, 4.5, 0)
	sp(-14, 0, 7)
	sp(14, 0, -7)
	sp(0, 1.5, -4)
	sp(0, 1.5, 4)

	it := func(kind string, x, y, z float64) {
		L.Items = append(L.Items, ItemSpot{kind, Vec{x, y, z}})
	}
	it("lance", 0, 1.5, 0)
	it("longshot", -10, 4.5, -21)
	it("ammo_longshot", 10, 4.5, 21)
	it("havoc", 0, 4.5, -21)
	it("ammo_havoc", 0, 4.5, 21)
	it("scatter", -14, 0, -6)
	it("scatter", 14, 0, 6)
	it("arc", -21.5, 4.5, 6)
	it("ion", 21.5, 4.5, -6)
	it("ammo_ion", -21, 0.5, 12)
	it("ammo_arc", 21, 0.5, -12)
	it("ammo_lance", 10, 4.5, -21)
	it("mega", 4, -0.5, 9)
	it("armor_heavy", -4, -0.5, -9)
	it("armor_light", -21, 0.5, -10)
	it("armor_light", 21, 0.5, 10)
	for _, p := range [][2]float64{{-9, -9}, {9, -9}, {-9, 9}, {9, 9}} {
		it("shard", p[0], -0.5, p[1])
	}
	it("health", -21, 0.5, 0)
	it("health", 21, 0.5, 0)
	it("health", -4, 1.5, 4)
	it("health", 4, 1.5, -4)
	it("health", -14, 4.5, -21)
	it("health", 14, 4.5, 21)
	it("ammo_scatter", -10.5, -0.5, 0)
	it("ammo_scatter", 10.5, -0.5, 0)
	it("ammo_blaster", 5, 0, -14)
	it("ammo_blaster", -5, 0, 14)
	it("smg", -6, 0, -14)
	it("bow", 6, 0, 14)
	it("bazooka", 21.5, 4.5, 10)
	it("paint", -21.5, 4.5, -10)
	it("ice", -14, 0, 8)
	it("laser", 14, 0, -8)
	it("ammo_smg", -14, 0, 12)
	it("ammo_bow", 14, 0, -12)
	it("ammo_ice", 18, 0.5, -8)

	L.Lights = []Vec{{0, 9, 0}, {-20, 8, -20}, {20, 8, 20}, {20, 8, -20}, {-20, 8, 20}, {-21, 8, 0}, {21, 8, 0}}
	return L
}
