package arena

// Dustworks is a small desert works yard: a tiered tower in the middle with
// a pad up to its top, rusty pipe runs and cargo boxes for cover, sheds in
// two corners and a catwalk from the west wall to the tower.
func Dustworks() *Level {
	const W = 20.0
	L := &Level{Key: "dustworks", Name: "Dustworks", Theme: "desert", Bounds: W, WallTop: 6}
	add := func(b Box) { L.Boxes = append(L.Boxes, b) }

	// ground and perimeter walls
	add(box(-W-1, -1, -W-1, W+1, 0, W+1, "floor"))
	add(box(-W-1, 0, -W-1, W+1, L.WallTop, -W, "wall"))
	add(box(-W-1, 0, W, W+1, L.WallTop, W+1, "wall"))
	add(box(-W-1, 0, -W, -W, L.WallTop, W, "wall"))
	add(box(W, 0, -W, W+1, L.WallTop, W, "wall"))

	// the tower: a core with two decks around it
	add(box(-1.5, 0, -1.5, 1.5, 9, 1.5, "metal"))
	add(box(-6, 2.5, -6, 6, 3, 6, "metal")) // lower deck
	for _, c := range [][2]float64{{-6, -6}, {5.4, -6}, {-6, 5.4}, {5.4, 5.4}} {
		add(box(c[0], 0, c[1], c[0]+0.6, 2.5, c[1]+0.6, "wall")) // deck legs
	}
	add(box(-3.5, 5.5, -3.5, 3.5, 6, 3.5, "metal")) // upper deck
	add(box(-6, 3, -6.1, 6, 3.9, -6, "trim"))
	// stairs: ground up to the lower deck on the south side
	for i := 0; i < 6; i++ {
		z0 := 5.5 + float64(i)
		add(box(-1.5, 0, z0, 1.5, 3-0.5*float64(i), z0+1, "step"))
	}
	// stairs: lower deck up to the upper deck along the north edge
	for i := 0; i < 5; i++ {
		x0 := -3.5 + float64(i)
		add(box(x0, 3, -6, x0+1, 3.5+0.5*float64(i), -3.5, "step"))
	}
	add(box(1.5, 3, -6, 3.5, 6, -3.5, "step"))

	// catwalk from the west wall to the lower deck, with stairs up to it
	add(box(-19, 2.5, -2, -6, 3, 2, "metal"))
	add(box(-12.5, 0, -2, -11.9, 2.5, -1.4, "wall"))
	add(box(-12.5, 0, 1.4, -11.9, 2.5, 2, "wall"))
	for i := 0; i < 5; i++ {
		z0 := 1.5 + float64(i)
		add(box(-20, 0, z0, -17, 3-0.5*float64(i), z0+1, "step"))
	}
	add(box(-20, 0, -2, -19, 3, 2, "step"))

	// sheds in two corners
	add(box(10, 0, -17, 17, 4, -11, "wall"))
	add(box(-17, 0, 11, -10, 4, 17, "wall"))
	// cargo boxes
	add(box(8, 0, 6, 14, 2.6, 8.5, "crate"))
	add(box(-14, 0, -13, -8, 2.6, -10.5, "crate"))
	add(box(15, 0, 12, 17.5, 2.6, 18, "crate"))
	// pipe runs: low enough to jump on
	add(box(-9, 0, 15, 6, 1, 16, "pipe"))
	add(box(4, 0, -16, 5, 1, -6.5, "pipe"))
	add(box(9, 0, -3, 19, 1, -2, "pipe"))
	add(box(-19, 4.5, -18, -3, 5.2, -17.3, "pipe")) // overhead, just for looks

	L.Pads = append(L.Pads,
		padTo(Vec{12, 0, 3}, Vec{2.5, 6, -2}, 2),
		padTo(Vec{-2.5, 6, 2.5}, Vec{0, 9, 0}, 3),
	)

	sp := func(x, y, z float64) {
		L.Spawns = append(L.Spawns, Spawn{Vec{x, y, z}, faceCenter(x, z)})
	}
	sp(-17, 0, -15)
	sp(11, 0, 16)
	sp(17, 0, -7)
	sp(-17, 0, 8)
	sp(-5, 0, 18)
	sp(6, 0, -18)
	sp(-15, 3, 0)
	sp(4, 3, 4)
	sp(-7, 0, -6)
	sp(9, 0, 10)

	it := func(kind string, x, y, z float64) {
		L.Items = append(L.Items, ItemSpot{kind, Vec{x, y, z}})
	}
	it("lance", 0, 9, 0)
	it("longshot", -16, 3, 0)
	it("ammo_longshot", 0, 0, 18)
	it("havoc", 4, 3, -4)
	it("ammo_havoc", -3, 6, 1)
	it("scatter", -12, 0, 6)
	it("ammo_scatter", 14, 0, -7)
	it("arc", 11, 0, 11)
	it("ammo_arc", -16, 0, -8)
	it("ion", -10, 3, 0)
	it("ammo_ion", 7, 0, -12)
	it("ammo_lance", 2, 6, 2)
	it("mega", -3, 0, -3)
	it("armor_heavy", -18, 0, -18)
	it("armor_light", 18, 0, 18)
	it("health", -18, 0, 18)
	it("health", 18, 0, -18)
	it("health", -7, 0, 9)
	it("health", 8, 0, -8)
	for _, p := range [][2]float64{{-4, 4}, {4, 4}, {-4, -4}} {
		it("shard", p[0], 3, p[1])
	}
	it("ammo_blaster", 0, 0, -12)
	it("ammo_blaster", 0, 0, 14)
	it("smg", -7.25, 0, -19.25)
	it("bow", -19.25, 0, 9.75)
	it("bazooka", 8.75, 0, 19.75)
	it("paint", 19.75, 0, 7.75)
	it("ice", 19.75, 0, -11.25)
	it("laser", -9.25, 0, 19.75)
	it("ammo_smg", -8.25, 0, -10.25)
	it("ammo_bow", 3.75, 0, -19.25)
	it("ammo_ice", 4.75, 0, 9.75)

	L.Lights = []Vec{{0, 11, 0}, {-14, 6, -14}, {14, 6, 14}, {14, 6, -14}, {-14, 6, 14}}
	return L
}
