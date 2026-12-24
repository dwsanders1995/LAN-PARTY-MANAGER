package arena

// Topside is two rooftops high over a city at dusk: a finished roof with a
// stair house and cooling units, and a taller roof still under construction,
// joined by a stepped bridge. Falling off is death.
func Topside() *Level {
	L := &Level{Key: "topside", Name: "Topside", Theme: "rooftop"}
	add := func(b Box) { L.Boxes = append(L.Boxes, b) }

	// roof A: the finished one
	add(box(-20, -40, -12, -2, 0, 12, "facade"))
	add(box(-20, 0, -12.2, -2, 0.6, -12, "trim"))
	add(box(-20, 0, 12, -2, 0.6, 12.2, "trim"))
	add(box(-20.2, 0, -12, -20, 0.6, 12, "trim"))
	add(box(-17, 0, -10, -11, 4, -5, "wall")) // stair house
	for i := 0; i < 8; i++ {                  // stairs up to its roof
		z0 := 1.5 - float64(i)
		add(box(-16, 0, z0, -12, 0.5*float64(i+1), z0+1, "step"))
	}
	add(box(-8, 0, 6, -5, 1.2, 10, "metal"))   // cooling units
	add(box(-8, 0, -10, -5, 1.2, -7, "metal")) //

	// bridge: steps up from roof A to roof B
	for i := 0; i < 6; i++ {
		x0 := -2.5 + float64(i)
		add(box(x0, -0.6, -2, x0+1, 0.5*float64(i+1), 2, "step"))
	}
	add(box(3.5, -0.6, -2, 4.5, 3, 2, "step"))

	// roof B: taller, under construction, with a half-built floor above
	add(box(4, -40, -10, 18, 3, 10, "facade"))
	add(box(10, 7, -10, 18, 7.5, 2, "metal"))
	for _, c := range [][2]float64{{10, -10}, {10, 1.4}, {17.4, -10}, {17.4, 1.4}, {13.7, -10}} {
		add(box(c[0], 3, c[1], c[0]+0.6, 7, c[1]+0.6, "wall")) // girders
	}
	for i := 0; i < 9; i++ { // stairs up to the half-built floor
		z0 := 9.5 - float64(i)
		add(box(16, 3, z0-1, 18, 3+0.5*float64(i+1), z0, "step"))
	}
	add(box(6, 3, -8, 8, 4.2, -4, "crate")) // stacked materials
	add(box(6, 3, 5, 9, 4.2, 7, "crate"))   //

	L.Pads = append(L.Pads,
		padTo(Vec{-15, 0, 8}, Vec{13, 7.5, -4}, 3),
		padTo(Vec{15, 7.5, -8}, Vec{-14, 4, -7}, 3),
	)

	sp := func(x, y, z float64) {
		L.Spawns = append(L.Spawns, Spawn{Vec{x, y, z}, faceCenter(x, z)})
	}
	sp(-19, 0, -11)
	sp(-19, 0, 11)
	sp(-4, 0, -11)
	sp(-4, 0, 11)
	sp(-13, 4, -8)
	sp(17, 3, -9)
	sp(5, 3, 9)
	sp(12, 3, 4)
	sp(12, 7.5, -2)

	it := func(kind string, x, y, z float64) {
		L.Items = append(L.Items, ItemSpot{kind, Vec{x, y, z}})
	}
	it("lance", 16, 7.5, -1)
	it("longshot", -12, 4, -6)
	it("ammo_longshot", 17, 7.5, -9)
	it("havoc", -15, 4, -8)
	it("ammo_havoc", 7, 3, 0)
	it("scatter", -4, 0, 0)
	it("ammo_scatter", 15, 3, -8)
	it("arc", -13, 0, 10)
	it("ion", 13, 3, 7)
	it("ammo_ion", -19, 0, 0)
	it("ammo_arc", 5, 3, -9)
	it("ammo_lance", -9, 0, -11)
	it("mega", 12, 7.5, -9)
	it("armor_heavy", -19, 0, -8)
	it("armor_light", 9, 3, -2)
	it("health", -6, 0, 3)
	it("health", -6, 0, -3)
	it("health", 16, 3, 9)
	it("ammo_blaster", -12, 0, 0)
	it("smg", -2.25, 0, 11.75)
	it("bow", 11.75, 7.5, 1.75)
	it("bazooka", 4.75, 3, 7.75)
	it("paint", -2.25, 0, -9.25)
	it("ice", -19.25, 0, 11.75)
	it("laser", 8.75, 3, 4.75)
	it("ammo_smg", -8.25, 0, 7.75)
	it("ammo_bow", 4.75, 3, -4.25)
	it("ammo_ice", -19.25, 0, 5.75)

	L.Lights = []Vec{{-11, 6, 0}, {11, 10, 0}, {-11, 5, 10}, {8, 6, 8}}
	return L
}

// Concourse is an airport terminal on three floors: the departures hall, a
// mezzanine round it with a bridge across the atrium, and a lounge up top.
func Concourse() *Level {
	L := &Level{Key: "concourse", Name: "Concourse", Theme: "terminal"}
	add := func(b Box) { L.Boxes = append(L.Boxes, b) }
	const W, D, H = 22.0, 14.0, 13.0

	add(box(-W-1, -1, -D-1, W+1, 0, D+1, "floor"))
	add(box(-W-1, 0, -D-1, W+1, H, -D, "wall"))
	add(box(-W-1, 0, D, W+1, H, D+1, "wall"))
	add(box(-W-1, 0, -D, -W, H, D, "wall"))
	add(box(W, 0, -D, W+1, H, D, "wall"))
	add(box(-W-1, H, -D-1, W+1, H+1, D+1, "ceiling"))

	// mezzanine: north and south balconies and a bridge across the atrium
	add(box(-W, 4, -D, W, 4.5, -8, "metal"))
	add(box(-W, 4, 8, W, 4.5, D, "metal"))
	add(box(-2, 4, -8, 2, 4.5, 8, "metal"))
	add(box(-W, 4.5, -8.1, -2, 5.5, -8, "glass")) // railings
	add(box(2, 4.5, -8.1, W, 5.5, -8, "glass"))
	add(box(-W, 4.5, 8, -2, 5.5, 8.1, "glass"))
	add(box(2, 4.5, 8, W, 5.5, 8.1, "glass"))
	for _, x := range []float64{-12, 0, 12} {
		for _, z := range []float64{-8.6, 8} {
			add(box(x-0.3, 0, z, x+0.3, 4, z+0.6, "wall")) // columns
		}
	}
	// stairs: west up to the north balcony, east up to the south one
	for i := 0; i < 9; i++ {
		h := 0.5 * float64(i+1)
		add(box(-W, 0, -1.5-float64(i), -18, h, -0.5-float64(i), "step"))
		add(box(18, 0, 0.5+float64(i), W, h, 1.5+float64(i), "step"))
	}
	// stairs from the north balcony up to the lounge
	for i := 0; i < 9; i++ {
		x0 := 0.5 + float64(i)
		add(box(x0, 4.5, -D, x0+1, 4.5+0.5*float64(i+1), -11.5, "step"))
	}
	add(box(9.5, 8.5, -D, W, 9, -8, "metal")) // lounge
	add(box(9.5, 9, -8.1, W, 10, -8, "glass"))

	// departures hall: check-in desks, seats and a sculpture
	add(box(-14, 0, -3, -8, 1.1, -2, "crate"))
	add(box(-14, 0, 2, -8, 1.1, 3, "crate"))
	add(box(8, 0, -3, 14, 1.1, -2, "crate"))
	add(box(8, 0, 2, 14, 1.1, 3, "crate"))
	add(box(-6, 0, -6, -4, 0.5, 6, "seat"))
	add(box(4, 0, -6, 6, 0.5, 6, "seat"))
	add(box(-1, 0, -1, 1, 3, 1, "glow"))
	// gate seating under the balconies
	add(box(-16, 0, -12, -6, 0.5, -11, "seat"))
	add(box(6, 0, 11, 16, 0.5, 12, "seat"))

	L.Pads = append(L.Pads,
		padTo(Vec{-16, 0, 5}, Vec{-16, 4.5, 11}, 2),
		padTo(Vec{16, 0, -5}, Vec{16, 4.5, -11}, 2),
	)

	sp := func(x, y, z float64) {
		L.Spawns = append(L.Spawns, Spawn{Vec{x, y, z}, faceCenter(x, z)})
	}
	sp(-20, 0, 12)
	sp(20, 0, -12)
	sp(-20, 0, 4)
	sp(20, 0, -4)
	sp(-10, 4.5, -11)
	sp(10, 4.5, 11)
	sp(-18, 4.5, 11)
	sp(18, 4.5, -10)
	sp(0, 4.5, 4)
	sp(20, 9, -11)

	it := func(kind string, x, y, z float64) {
		L.Items = append(L.Items, ItemSpot{kind, Vec{x, y, z}})
	}
	it("lance", 16, 9, -11)
	it("longshot", 13, 9, -9)
	it("ammo_longshot", -20, 4.5, -12)
	it("havoc", 0, 4.5, -3)
	it("ammo_havoc", -20, 4.5, 11)
	it("scatter", -11, 0, 0)
	it("scatter", 11, 0, 0)
	it("arc", -4, 4.5, -11)
	it("ion", 4, 4.5, 11)
	it("ammo_ion", -14, 0, -9)
	it("ammo_arc", 14, 0, 9)
	it("ammo_lance", 20, 4.5, -10)
	it("mega", 0, 0, 10)
	it("armor_heavy", 0, 0, -10)
	it("armor_light", -16, 4.5, 11)
	it("health", -19, 0, -12)
	it("health", 19, 0, 12)
	it("health", -8, 4.5, -10)
	it("health", 8, 4.5, 10)
	it("ammo_scatter", 0, 0, 6)
	it("ammo_blaster", -2, 0, -6)
	it("ammo_blaster", 2, 0, 6)
	it("smg", -8.25, 0, 13.75)
	it("bow", -7.25, 0, -4.25)
	it("bazooka", 21.75, 0, -3.25)
	it("paint", 7.75, 0, -13.25)
	it("ice", -21.25, 0, 2.75)
	it("laser", -3.25, 4.5, 13.75)
	it("ammo_smg", 6.75, 0, -6.25)
	it("ammo_bow", -7.25, 0, 6.75)
	it("ammo_ice", 15.75, 0, 3.75)

	L.Lights = []Vec{{-12, 11, 0}, {12, 11, 0}, {0, 11, -10}, {0, 11, 10}, {16, 11.5, -11}}
	return L
}
