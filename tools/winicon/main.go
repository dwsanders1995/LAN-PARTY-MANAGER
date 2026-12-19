// Command winicon writes a Windows resource object (.syso) that gives the
// launcher its icon. Go links any .syso file in the package automatically.
//
//	go run ./tools/winicon -o rsrc_windows_amd64.syso winres/icon-16.png winres/icon-32.png ...
//
// Each PNG becomes one size of the icon (Windows Vista and later read
// PNG-compressed icon images directly).
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	_ "image/png"
	"log"
	"os"
	"sort"
)

const (
	rtIcon      = 3
	rtGroupIcon = 14
	rtManifest  = 24
	langEnUS    = 0x0409
)

type icon struct {
	w, h int
	data []byte
}

func main() {
	out := flag.String("o", "rsrc_windows_amd64.syso", "output .syso file")
	manifestPath := flag.String("manifest", "", "application manifest to embed")
	icoPath := flag.String("ico", "", "also write the icon as a .ico file")
	flag.Parse()
	if flag.NArg() == 0 {
		log.Fatal("usage: winicon -o out.syso icon.png...")
	}
	var icons []icon
	for _, path := range flag.Args() {
		data, err := os.ReadFile(path)
		if err != nil {
			log.Fatal(err)
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || format != "png" {
			log.Fatalf("%s: not a PNG: %v", path, err)
		}
		if cfg.Width > 256 || cfg.Height > 256 {
			log.Fatalf("%s: icons can be at most 256x256", path)
		}
		icons = append(icons, icon{cfg.Width, cfg.Height, data})
	}
	sort.Slice(icons, func(i, j int) bool { return icons[i].w < icons[j].w })
	var manifest []byte
	if *manifestPath != "" {
		var err error
		if manifest, err = os.ReadFile(*manifestPath); err != nil {
			log.Fatal(err)
		}
	}
	if err := os.WriteFile(*out, buildCOFF(icons, manifest), 0o644); err != nil {
		log.Fatal(err)
	}
	if *icoPath != "" {
		if err := os.WriteFile(*icoPath, icoFile(icons), 0o644); err != nil {
			log.Fatal(err)
		}
	}
	fmt.Printf("wrote %s with %d icon sizes\n", *out, len(icons))
}

// leaf is one resource: its type, id and bytes.
type leaf struct {
	typ, id uint32
	data    []byte
}

func groupIcon(icons []icon) []byte {
	var b bytes.Buffer
	w := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	w(uint16(0))
	w(uint16(1)) // icon
	w(uint16(len(icons)))
	for i, ic := range icons {
		w(uint8(ic.w % 256)) // 0 means 256
		w(uint8(ic.h % 256))
		w(uint8(0))
		w(uint8(0))
		w(uint16(1))
		w(uint16(32))
		w(uint32(len(ic.data)))
		w(uint16(i + 1))
	}
	return b.Bytes()
}

// icoFile writes the icon sizes as a .ico file with PNG images.
func icoFile(icons []icon) []byte {
	var b bytes.Buffer
	w := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	w(uint16(0))
	w(uint16(1))
	w(uint16(len(icons)))
	off := 6 + 16*len(icons)
	for _, ic := range icons {
		w(uint8(ic.w % 256))
		w(uint8(ic.h % 256))
		w(uint8(0))
		w(uint8(0))
		w(uint16(1))
		w(uint16(32))
		w(uint32(len(ic.data)))
		w(uint32(off))
		off += len(ic.data)
	}
	for _, ic := range icons {
		b.Write(ic.data)
	}
	return b.Bytes()
}

// buildCOFF lays out a .rsrc section (resource directory tree, data entries
// and data) inside an AMD64 COFF object with one relocation per data entry.
func buildCOFF(icons []icon, manifest []byte) []byte {
	var leaves []leaf
	for i, ic := range icons {
		leaves = append(leaves, leaf{rtIcon, uint32(i + 1), ic.data})
	}
	leaves = append(leaves, leaf{rtGroupIcon, 1, groupIcon(icons)})
	types := []uint32{rtIcon, rtGroupIcon}
	if manifest != nil {
		leaves = append(leaves, leaf{rtManifest, 1, manifest})
		types = append(types, rtManifest)
	}
	byType := map[uint32][]leaf{}
	for _, l := range leaves {
		byType[l.typ] = append(byType[l.typ], l)
	}

	// Sizes: a directory is 16 bytes plus 8 per entry; a data entry is 16.
	const dirHdr, dirEnt, dataEnt = 16, 8, 16
	rootSize := dirHdr + dirEnt*len(types)
	off := rootSize
	typeOff := map[uint32]int{}
	for _, t := range types {
		typeOff[t] = off
		off += dirHdr + dirEnt*len(byType[t])
	}
	langOff := make([]int, len(leaves))
	for i := range leaves {
		langOff[i] = off
		off += dirHdr + dirEnt
	}
	entryOff := make([]int, len(leaves))
	for i := range leaves {
		entryOff[i] = off
		off += dataEnt
	}
	dataOff := make([]int, len(leaves))
	for i, l := range leaves {
		off = (off + 7) &^ 7
		dataOff[i] = off
		off += len(l.data)
	}
	section := make([]byte, (off+7)&^7)
	le := binary.LittleEndian
	putDir := func(at, n int) {
		le.PutUint16(section[at+14:], uint16(n)) // NumberOfIdEntries
	}
	putEnt := func(at int, id uint32, target int, subdir bool) {
		le.PutUint32(section[at:], id)
		v := uint32(target)
		if subdir {
			v |= 0x80000000
		}
		le.PutUint32(section[at+4:], v)
	}

	putDir(0, len(types))
	for i, t := range types {
		putEnt(dirHdr+dirEnt*i, t, typeOff[t], true)
	}
	idx := 0
	for _, t := range types {
		putDir(typeOff[t], len(byType[t]))
		for j, l := range byType[t] {
			putEnt(typeOff[t]+dirHdr+dirEnt*j, l.id, langOff[idx], true)
			idx++
		}
	}
	var relocs []int
	for i, l := range leaves {
		putDir(langOff[i], 1)
		putEnt(langOff[i]+dirHdr, langEnUS, entryOff[i], false)
		le.PutUint32(section[entryOff[i]:], uint32(dataOff[i])) // fixed up by the linker
		le.PutUint32(section[entryOff[i]+4:], uint32(len(l.data)))
		relocs = append(relocs, entryOff[i])
		copy(section[dataOff[i]:], l.data)
	}

	// COFF: file header, one section header, raw data, relocations, symbols.
	const fileHdr, secHdr, relocSize, symSize = 20, 40, 10, 18
	rawPtr := fileHdr + secHdr
	relocPtr := rawPtr + len(section)
	symPtr := relocPtr + relocSize*len(relocs)

	var b bytes.Buffer
	w := func(v any) { binary.Write(&b, le, v) }
	w(uint16(0x8664)) // AMD64
	w(uint16(1))      // sections
	w(uint32(0))      // timestamp
	w(uint32(symPtr))
	w(uint32(1)) // symbols
	w(uint16(0)) // optional header size
	w(uint16(0)) // characteristics

	b.WriteString(".rsrc\x00\x00\x00")
	w(uint32(0)) // virtual size
	w(uint32(0)) // virtual address
	w(uint32(len(section)))
	w(uint32(rawPtr))
	w(uint32(relocPtr))
	w(uint32(0)) // line numbers
	w(uint16(len(relocs)))
	w(uint16(0))
	w(uint32(0x40000040)) // initialized data, readable

	b.Write(section)
	for _, r := range relocs {
		w(uint32(r))
		w(uint32(0))      // symbol 0: the .rsrc section
		w(uint16(0x0003)) // IMAGE_REL_AMD64_ADDR32NB
	}
	b.WriteString(".rsrc\x00\x00\x00")
	w(uint32(0)) // value
	w(int16(1))  // section number
	w(uint16(0)) // type
	w(uint8(3))  // storage class: static
	w(uint8(0))  // aux symbols
	w(uint32(4)) // empty string table
	return b.Bytes()
}
