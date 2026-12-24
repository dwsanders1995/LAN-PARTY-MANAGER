package arena

// Backrooms is a liminal office maze under buzzing fluorescent panels:
// yellow wallpapered blocks and pillars split damp carpet into open hub
// chambers joined by corridors, with a walkway all round the outside walls
// so every room has more than one way in and out.
func Backrooms() *Level {
	const W, H = 24.0, 3.8 // half width, and the ceiling height
	L := &Level{Key: "backrooms", Name: "Backrooms", Theme: "backrooms", Bounds: W, WallTop: H}
	add := func(b Box) { L.Boxes = append(L.Boxes, b) }

	// carpet, perimeter walls and the drop ceiling
	add(box(-W-1, -1, -W-1, W+1, 0, W+1, "floor"))
	add(box(-W-1, 0, -W-1, W+1, H, -W, "wall"))
	add(box(-W-1, 0, W, W+1, H, W+1, "wall"))
	add(box(-W-1, 0, -W, -W, H, W, "wall"))
	add(box(W, 0, -W, W+1, H, W, "wall"))
	add(box(-W-1, H, -W-1, W+1, H+0.6, W+1, "ceiling"))

	// wallpapered blocks and pillars, floor to ceiling
	wall := func(x0, z0, x1, z1 float64) { add(box(x0, 0, z0, x1, H, z1, "wall")) }
	wall(-20, -20, -12, -16)
	wall(-2, -20, 2, -16)
	wall(12, -20, 18, -16)
	wall(-20, -16, -16, -14)
	wall(16, -16, 20, -14)
	wall(-12, -14, -4, -10)
	wall(4, -14, 12, -10)
	wall(-18, -10, -14, -8)
	wall(-4, -10, 2, -6)
	wall(14, -10, 18, -8)
	wall(-20, -6, -14, -2)
	wall(16, -6, 22, -2)
	wall(-6, -4, -2, 4)
	wall(4, -4, 8, 4)
	wall(-20, 2, -14, 6)
	wall(16, 2, 22, 6)
	wall(-2, 6, 4, 10)
	wall(-18, 8, -14, 10)
	wall(12, 8, 16, 10)
	wall(-12, 10, -4, 14)
	wall(4, 10, 12, 14)
	wall(-20, 14, -16, 16)
	wall(16, 14, 20, 16)
	wall(-18, 16, -12, 20)
	wall(-2, 16, 2, 20)
	wall(12, 16, 18, 20)

	// baseboards along the foot of the blocks
	blocks := append([]Box(nil), L.Boxes[6:]...) // after the floor, walls and ceiling
	for _, b := range blocks {
		add(box(b.Min.X-0.08, 0, b.Min.Z-0.08, b.Max.X+0.08, 0.25, b.Max.Z+0.08, "hull"))
	}
	// damp patches soaking through the carpet
	for _, p := range [][4]float64{{-9, -3, -5, 1}, {9, 1, 13, 4}, {-3, 15, 1, 18}, {15, -22, 20, -19}, {-21, 19, -16, 22.5}} {
		add(box(p[0], 0, p[1], p[2], 0.01, p[3], "hull"))
	}

	// abandoned office furniture: desks and filing cabinets to duck behind
	desk := func(x0, z0, x1, z1 float64) { add(box(x0, 0, z0, x1, 0.9, z1, "crate")) }
	cabinet := func(x, z float64) { add(box(x, 0, z, x+1.2, 1.6, z+1.2, "metal")) }
	desk(-11, -22.5, -7, -21)
	desk(6, 21, 10, 22.5)
	desk(-22.5, 8, -21, 12)
	desk(21, -12, 22.5, -8)
	desk(-10, 2, -8.5, 5)
	desk(9, -5, 10.5, -2)
	cabinet(-22.8, -19)
	cabinet(21.6, 17.8)
	cabinet(21.6, -19)
	cabinet(-22.8, 17.8)
	cabinet(-13.5, -8.5)
	cabinet(12.5, 7)

	L.Pads = []Pad{} // none here; the client expects a list, not null

	sp := func(x, y, z float64) {
		L.Spawns = append(L.Spawns, Spawn{Vec{x, y, z}, faceCenter(x, z)})
	}
	sp(-22, 0, -22)
	sp(22, 0, 22)
	sp(22, 0, -22)
	sp(-22, 0, 22)
	sp(0, 0, -22)
	sp(0, 0, 22)
	sp(-22, 0, 0)
	sp(22, 0, 0)
	sp(-9, 0, -17)
	sp(9, 0, 17)
	sp(-11, 0, 8)
	sp(11, 0, -8)
	sp(0, 0, -4)
	sp(0, 0, 4)

	it := func(kind string, x, y, z float64) {
		L.Items = append(L.Items, ItemSpot{kind, Vec{x, y, z}})
	}
	it("lance", 1, 0, 0)
	it("longshot", -22, 0, -21)
	it("ammo_longshot", 22, 0, 22)
	it("havoc", 9, 0, -17)
	it("ammo_havoc", -9, 0, 17)
	it("scatter", -12, 0, 0)
	it("scatter", 12, 0, 0)
	it("arc", 0, 0, -4.5)
	it("ion", 0, 0, 4.5)
	it("ammo_ion", -6, 0, -20)
	it("ammo_arc", 6, 0, 20)
	it("ammo_lance", 22, 0, -22)
	it("mega", -22, 0, 22)
	it("armor_heavy", 22, 0, 8)
	it("armor_light", -22, 0, -8)
	it("armor_light", 4, 0, 22)
	for _, p := range [][2]float64{{-1, -4.5}, {1, -4.5}, {-1, 4.5}, {1, 4.5}} {
		it("shard", p[0], 0, p[1])
	}
	it("health", -16, 0, -22)
	it("health", 16, 0, 22)
	it("health", -22, 0, 16)
	it("health", 22, 0, -16)
	it("health", -8, 0, 8)
	it("health", 8, 0, -8)
	it("ammo_scatter", -14, 0, 14.5)
	it("ammo_scatter", 14, 0, -14.5)
	it("ammo_blaster", -4, 0, -16)
	it("ammo_blaster", 4, 0, 16)
	it("smg", -15, 0, -15)
	it("bow", 15, 0, 15)
	it("bazooka", -6, 0, 18)
	it("paint", 6, 0, -18)
	it("ice", -18, 0, 11)
	it("laser", 18, 0, -11)
	it("ammo_smg", -10, 0, -6)
	it("ammo_bow", 10, 0, 6)
	it("ammo_ice", 0, 0, 12)

	// one light under each stretch of fluorescent panels
	for _, x := range []float64{-16, -8, 0, 8, 16} {
		for _, z := range []float64{-16, -8, 0, 8, 16} {
			L.Lights = append(L.Lights, Vec{x, H - 0.4, z})
		}
	}
	return L
}
