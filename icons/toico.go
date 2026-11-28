// Command toico converts a PNG, JPEG, or SVG image into Windows/web icon files.
//
// Usage:
//
//	go run ./icons -in logo.png -out icon.ico
//	go run ./icons -in logo.png -out ./icons/ -android -apple -favicon
//	go run ./icons -in logo.svg -out icon.ico -sizes 16,32,48,256
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Default export sizes / filenames (all written next to icon.ico).
var (
	windowsICOName = "icon.ico"
	faviconName    = "favicon.ico"
	faviconSizes   = []int{16, 32, 48}

	appleTouchName = "apple-touch-icon.png"
	appleTouchSize = 180

	androidIcons = []struct {
		name string
		size int
	}{
		{"icon-192x192.png", 192},
		{"icon-512x512.png", 512},
		{"icon-maskable-512x512.png", 512},
	}
)

func main() {
	inPath := flag.String("in", "", "Input image path (.png, .jpg, .jpeg, .svg)")
	outPath := flag.String("out", "icon.ico", "Output .ico path, or a directory (uses icon.ico inside it)")
	sizesFlag := flag.String("sizes", "16,32,48,256", "Comma-separated sizes for Windows icon.ico (1–256)")
	doAndroid := flag.Bool("android", false, "Also write Android/web-manifest PNGs (192, 512, maskable 512)")
	doApple := flag.Bool("apple", false, "Also write apple-touch-icon.png (180×180)")
	doFavicon := flag.Bool("favicon", false, "Also write favicon.ico (16, 32, 48)")
	flag.Parse()

	if *inPath == "" {
		if flag.NArg() >= 1 {
			*inPath = flag.Arg(0)
		}
	}
	if flag.NArg() >= 2 && *outPath == "icon.ico" {
		*outPath = flag.Arg(1)
	}
	if *inPath == "" {
		fmt.Fprintln(os.Stderr, "usage: go run ./icons -in <image> [-out icon.ico|dir] [-sizes 16,32,48,256] [-android] [-apple] [-favicon]")
		os.Exit(2)
	}

	sizes, err := parseSizes(*sizesFlag, 1, 256)
	if err != nil {
		fatal(err)
	}

	outDir, icoPath, err := resolveOutput(*outPath)
	if err != nil {
		fatal(err)
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		fatal(err)
	}

	maxPx := maxIntSlice(sizes)
	if *doFavicon {
		maxPx = maxInt(maxPx, maxIntSlice(faviconSizes))
	}
	if *doApple {
		maxPx = maxInt(maxPx, appleTouchSize)
	}
	if *doAndroid {
		for _, a := range androidIcons {
			maxPx = maxInt(maxPx, a.size)
		}
	}

	img, err := loadImage(*inPath, maxPx)
	if err != nil {
		fatal(err)
	}

	if err := writeICO(icoPath, img, sizes); err != nil {
		fatal(err)
	}
	fmt.Printf("wrote %s (%d sizes)\n", icoPath, len(sizes))

	if *doFavicon {
		path := filepath.Join(outDir, faviconName)
		if err := writeICO(path, img, faviconSizes); err != nil {
			fatal(err)
		}
		fmt.Printf("wrote %s (%d sizes)\n", path, len(faviconSizes))
	}

	if *doApple {
		path := filepath.Join(outDir, appleTouchName)
		// iOS historically composites transparency onto black; flatten onto white.
		icon := flattenOpaque(resizeNearest(img, appleTouchSize, appleTouchSize), color.White)
		if err := writePNG(path, icon); err != nil {
			fatal(err)
		}
		fmt.Printf("wrote %s (%dx%d)\n", path, appleTouchSize, appleTouchSize)
	}

	if *doAndroid {
		for _, a := range androidIcons {
			path := filepath.Join(outDir, a.name)
			var icon image.Image
			if strings.Contains(a.name, "maskable") {
				icon = makeMaskable(img, a.size)
			} else {
				icon = resizeNearest(img, a.size, a.size)
			}
			if err := writePNG(path, icon); err != nil {
				fatal(err)
			}
			fmt.Printf("wrote %s (%dx%d)\n", path, a.size, a.size)
		}
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}

// resolveOutput treats -out as either a file path or a directory.
// When out is a directory, the Windows icon is written as icon.ico inside it.
func resolveOutput(out string) (dir, icoPath string, err error) {
	out = filepath.Clean(out)
	if isOutputDir(out) {
		return out, filepath.Join(out, windowsICOName), nil
	}
	return filepath.Dir(out), out, nil
}

func isOutputDir(out string) bool {
	if strings.HasSuffix(out, string(os.PathSeparator)) || strings.HasSuffix(out, "/") {
		return true
	}
	if info, err := os.Stat(out); err == nil && info.IsDir() {
		return true
	}
	ext := strings.ToLower(filepath.Ext(out))
	if ext == "" {
		return true
	}
	return false
}

func parseSizes(s string, min, max int) ([]int, error) {
	parts := strings.Split(s, ",")
	sizes := make([]int, 0, len(parts))
	seen := map[int]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < min || n > max {
			return nil, fmt.Errorf("invalid size %q (must be %d–%d)", p, min, max)
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		sizes = append(sizes, n)
	}
	if len(sizes) == 0 {
		return nil, fmt.Errorf("no sizes specified")
	}
	return sizes, nil
}

func maxIntSlice(sizes []int) int {
	m := 0
	for _, s := range sizes {
		if s > m {
			m = s
		}
	}
	return m
}

func loadImage(path string, svgSize int) (image.Image, error) {
	if svgSize < 256 {
		svgSize = 256
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".png":
		return png.Decode(f)
	case ".jpg", ".jpeg":
		return jpeg.Decode(f)
	case ".svg":
		data, err := io.ReadAll(f)
		if err != nil {
			return nil, err
		}
		return rasterizeSVG(data, svgSize)
	default:
		// Sniff by content if extension is missing/unusual.
		data, err := io.ReadAll(f)
		if err != nil {
			return nil, err
		}
		trimmed := bytes.TrimSpace(data)
		switch {
		case bytes.HasPrefix(trimmed, []byte("\x89PNG")):
			return png.Decode(bytes.NewReader(data))
		case bytes.HasPrefix(trimmed, []byte("\xff\xd8")):
			return jpeg.Decode(bytes.NewReader(data))
		case bytes.HasPrefix(trimmed, []byte("<svg")) || bytes.HasPrefix(trimmed, []byte("<?xml")) || bytes.Contains(trimmed[:min(512, len(trimmed))], []byte("<svg")):
			return rasterizeSVG(data, svgSize)
		default:
			return nil, fmt.Errorf("unsupported image type %q (use png, jpeg, or svg)", ext)
		}
	}
}

func writePNG(path string, img image.Image) error {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

// flattenOpaque draws src onto an opaque background.
func flattenOpaque(src image.Image, bg color.Color) *image.NRGBA {
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Over)
	return dst
}

// makeMaskable places the icon in the Android maskable safe zone (80% of the
// canvas, centered) on an opaque white background.
func makeMaskable(src image.Image, size int) *image.NRGBA {
	safe := int(math.Round(float64(size) * 0.8))
	if safe < 1 {
		safe = 1
	}
	inner := resizeNearest(src, safe, safe)
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	off := (size - safe) / 2
	r := image.Rect(off, off, off+safe, off+safe)
	draw.Draw(dst, r, inner, image.Point{}, draw.Over)
	return dst
}

// writeICO writes a Windows ICO containing PNG-compressed images at each size.
func writeICO(path string, src image.Image, sizes []int) error {
	type entry struct {
		width, height int
		png           []byte
	}
	entries := make([]entry, 0, len(sizes))
	for _, size := range sizes {
		resized := resizeNearest(src, size, size)
		var buf bytes.Buffer
		if err := png.Encode(&buf, resized); err != nil {
			return fmt.Errorf("encode %dx%d png: %w", size, size, err)
		}
		entries = append(entries, entry{width: size, height: size, png: buf.Bytes()})
	}

	var out bytes.Buffer
	// ICONDIR
	_ = binary.Write(&out, binary.LittleEndian, uint16(0)) // reserved
	_ = binary.Write(&out, binary.LittleEndian, uint16(1)) // type: icon
	_ = binary.Write(&out, binary.LittleEndian, uint16(len(entries)))

	offset := 6 + 16*len(entries)
	for _, e := range entries {
		w, h := e.width, e.height
		if w >= 256 {
			w = 0
		}
		if h >= 256 {
			h = 0
		}
		_ = binary.Write(&out, binary.LittleEndian, uint8(w))
		_ = binary.Write(&out, binary.LittleEndian, uint8(h))
		_ = binary.Write(&out, binary.LittleEndian, uint8(0))  // color count
		_ = binary.Write(&out, binary.LittleEndian, uint8(0))  // reserved
		_ = binary.Write(&out, binary.LittleEndian, uint16(1)) // planes
		_ = binary.Write(&out, binary.LittleEndian, uint16(32))
		_ = binary.Write(&out, binary.LittleEndian, uint32(len(e.png)))
		_ = binary.Write(&out, binary.LittleEndian, uint32(offset))
		offset += len(e.png)
	}
	for _, e := range entries {
		if _, err := out.Write(e.png); err != nil {
			return err
		}
	}
	return os.WriteFile(path, out.Bytes(), 0o644)
}

// resizeNearest scales src to width×height with nearest-neighbor sampling.
func resizeNearest(src image.Image, width, height int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, width, height))
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw == 0 || sh == 0 {
		return dst
	}
	for y := 0; y < height; y++ {
		sy := sb.Min.Y + y*sh/height
		for x := 0; x < width; x++ {
			sx := sb.Min.X + x*sw/width
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	return dst
}

// ---------------------------------------------------------------------------
// Minimal SVG rasterizer (stdlib only). Supports common icon primitives:
// rect, circle, ellipse, line, polyline, polygon, path (M/L/H/V/C/Q/Z),
// solid fills/strokes, opacity, viewBox, and basic translate/scale/matrix.
// ---------------------------------------------------------------------------

type svgDoc struct {
	XMLName xml.Name
	Width   string   `xml:"width,attr"`
	Height  string   `xml:"height,attr"`
	ViewBox string   `xml:"viewBox,attr"`
	Nodes   []svgNode `xml:",any"`
}

type svgNode struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Nodes   []svgNode  `xml:",any"`
}

func (n svgNode) attr(name string) string {
	for _, a := range n.Attrs {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func rasterizeSVG(data []byte, size int) (image.Image, error) {
	data = bytes.TrimSpace(data)
	// Strip XML declaration / DOCTYPE noise that can confuse strict parsers.
	if i := bytes.Index(data, []byte("<svg")); i > 0 {
		data = data[i:]
	}

	var doc svgDoc
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse svg: %w", err)
	}

	vbMinX, vbMinY, vbW, vbH := 0.0, 0.0, 0.0, 0.0
	if doc.ViewBox != "" {
		parts := strings.Fields(strings.ReplaceAll(doc.ViewBox, ",", " "))
		if len(parts) == 4 {
			vbMinX, _ = strconv.ParseFloat(parts[0], 64)
			vbMinY, _ = strconv.ParseFloat(parts[1], 64)
			vbW, _ = strconv.ParseFloat(parts[2], 64)
			vbH, _ = strconv.ParseFloat(parts[3], 64)
		}
	}
	if vbW <= 0 || vbH <= 0 {
		vbW = parseLength(doc.Width, float64(size))
		vbH = parseLength(doc.Height, float64(size))
	}
	if vbW <= 0 {
		vbW = float64(size)
	}
	if vbH <= 0 {
		vbH = float64(size)
	}

	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	draw.Draw(img, img.Bounds(), image.Transparent, image.Point{}, draw.Src)

	sx := float64(size) / vbW
	sy := float64(size) / vbH
	// Preserve aspect: fit inside square.
	scale := math.Min(sx, sy)
	ox := (float64(size) - vbW*scale) / 2
	oy := (float64(size) - vbH*scale) / 2

	ctm := affine{
		a: scale, e: -vbMinX*scale + ox,
		d: scale, f: -vbMinY*scale + oy,
	}
	drawSVGNodes(img, doc.Nodes, ctm, 1)
	return img, nil
}

type affine struct {
	a, b, c, d, e, f float64 // [a c e; b d f; 0 0 1]
}

func identity() affine { return affine{a: 1, d: 1} }

func (m affine) mul(n affine) affine {
	return affine{
		a: m.a*n.a + m.c*n.b,
		b: m.b*n.a + m.d*n.b,
		c: m.a*n.c + m.c*n.d,
		d: m.b*n.c + m.d*n.d,
		e: m.a*n.e + m.c*n.f + m.e,
		f: m.b*n.e + m.d*n.f + m.f,
	}
}

func (m affine) apply(x, y float64) (float64, float64) {
	return m.a*x + m.c*y + m.e, m.b*x + m.d*y + m.f
}

func parseTransform(s string) affine {
	m := identity()
	s = strings.TrimSpace(s)
	for s != "" {
		s = strings.TrimLeft(s, " ,")
		if s == "" {
			break
		}
		paren := strings.IndexByte(s, '(')
		if paren < 0 {
			break
		}
		name := strings.TrimSpace(s[:paren])
		end := strings.IndexByte(s[paren:], ')')
		if end < 0 {
			break
		}
		argsStr := s[paren+1 : paren+end]
		s = s[paren+end+1:]
		args := splitNumbers(argsStr)
		switch name {
		case "translate":
			tx, ty := 0.0, 0.0
			if len(args) >= 1 {
				tx = args[0]
			}
			if len(args) >= 2 {
				ty = args[1]
			}
			m = m.mul(affine{a: 1, d: 1, e: tx, f: ty})
		case "scale":
			sx, sy := 1.0, 1.0
			if len(args) >= 1 {
				sx = args[0]
				sy = sx
			}
			if len(args) >= 2 {
				sy = args[1]
			}
			m = m.mul(affine{a: sx, d: sy})
		case "matrix":
			if len(args) >= 6 {
				m = m.mul(affine{a: args[0], b: args[1], c: args[2], d: args[3], e: args[4], f: args[5]})
			}
		}
	}
	return m
}

func drawSVGNodes(img *image.NRGBA, nodes []svgNode, parent affine, opacity float64) {
	for _, n := range nodes {
		name := strings.ToLower(n.XMLName.Local)
		op := opacity * parseOpacity(n.attr("opacity"), 1)
		ctm := parent
		if t := n.attr("transform"); t != "" {
			ctm = parent.mul(parseTransform(t))
		}

		switch name {
		case "g", "svg", "symbol":
			drawSVGNodes(img, n.Nodes, ctm, op)
		case "rect":
			drawRect(img, n, ctm, op)
		case "circle":
			drawCircle(img, n, ctm, op)
		case "ellipse":
			drawEllipse(img, n, ctm, op)
		case "line":
			drawLine(img, n, ctm, op)
		case "polyline":
			drawPoly(img, n, ctm, op, false)
		case "polygon":
			drawPoly(img, n, ctm, op, true)
		case "path":
			drawPath(img, n, ctm, op)
		}
	}
}

func drawRect(img *image.NRGBA, n svgNode, m affine, opacity float64) {
	x := parseFloat(n.attr("x"), 0)
	y := parseFloat(n.attr("y"), 0)
	w := parseFloat(n.attr("width"), 0)
	h := parseFloat(n.attr("height"), 0)
	if w <= 0 || h <= 0 {
		return
	}
	pts := []point{
		{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h},
	}
	fillStrokePoly(img, pts, true, n, m, opacity)
}

func drawCircle(img *image.NRGBA, n svgNode, m affine, opacity float64) {
	cx := parseFloat(n.attr("cx"), 0)
	cy := parseFloat(n.attr("cy"), 0)
	r := parseFloat(n.attr("r"), 0)
	if r <= 0 {
		return
	}
	pts := ellipsePoints(cx, cy, r, r, 64)
	fillStrokePoly(img, pts, true, n, m, opacity)
}

func drawEllipse(img *image.NRGBA, n svgNode, m affine, opacity float64) {
	cx := parseFloat(n.attr("cx"), 0)
	cy := parseFloat(n.attr("cy"), 0)
	rx := parseFloat(n.attr("rx"), 0)
	ry := parseFloat(n.attr("ry"), 0)
	if rx <= 0 || ry <= 0 {
		return
	}
	pts := ellipsePoints(cx, cy, rx, ry, 64)
	fillStrokePoly(img, pts, true, n, m, opacity)
}

func drawLine(img *image.NRGBA, n svgNode, m affine, opacity float64) {
	x1 := parseFloat(n.attr("x1"), 0)
	y1 := parseFloat(n.attr("y1"), 0)
	x2 := parseFloat(n.attr("x2"), 0)
	y2 := parseFloat(n.attr("y2"), 0)
	stroke, ok := parsePaint(n.attr("stroke"), n.attr("style"), "stroke")
	if !ok || stroke.A == 0 {
		return
	}
	sw := parseFloat(n.attr("stroke-width"), 1)
	if sw <= 0 {
		sw = 1
	}
	stroke.A = uint8(float64(stroke.A) * opacity * parseOpacity(n.attr("stroke-opacity"), 1))
	ax, ay := m.apply(x1, y1)
	bx, by := m.apply(x2, y2)
	// Approximate stroke width under uniform-ish scale.
	scale := (math.Hypot(m.a, m.b) + math.Hypot(m.c, m.d)) / 2
	strokeLine(img, ax, ay, bx, by, sw*scale, stroke)
}

func drawPoly(img *image.NRGBA, n svgNode, m affine, opacity float64, closed bool) {
	pts := parsePoints(n.attr("points"))
	if len(pts) < 2 {
		return
	}
	fillStrokePoly(img, pts, closed, n, m, opacity)
}

func drawPath(img *image.NRGBA, n svgNode, m affine, opacity float64) {
	subpaths := parsePath(n.attr("d"))
	for _, sp := range subpaths {
		if len(sp) < 2 {
			continue
		}
		fillStrokePoly(img, sp, true, n, m, opacity)
	}
}

func fillStrokePoly(img *image.NRGBA, pts []point, closed bool, n svgNode, m affine, opacity float64) {
	if len(pts) == 0 {
		return
	}
	xf := make([]point, len(pts))
	for i, p := range pts {
		x, y := m.apply(p.x, p.y)
		xf[i] = point{x, y}
	}

	fill, hasFill := parsePaint(n.attr("fill"), n.attr("style"), "fill")
	if n.attr("fill") == "none" {
		hasFill = false
	}
	if hasFill && fill.A > 0 && closed {
		fill.A = uint8(float64(fill.A) * opacity * parseOpacity(n.attr("fill-opacity"), 1))
		fillPolygon(img, xf, fill)
	}

	stroke, hasStroke := parsePaint(n.attr("stroke"), n.attr("style"), "stroke")
	if n.attr("stroke") == "" && !styleHas(n.attr("style"), "stroke") {
		hasStroke = false
	}
	if hasStroke && stroke.A > 0 {
		sw := parseFloat(n.attr("stroke-width"), 1)
		if v := styleValue(n.attr("style"), "stroke-width"); v != "" {
			sw = parseFloat(v, sw)
		}
		if sw <= 0 {
			sw = 1
		}
		stroke.A = uint8(float64(stroke.A) * opacity * parseOpacity(n.attr("stroke-opacity"), 1))
		scale := (math.Hypot(m.a, m.b) + math.Hypot(m.c, m.d)) / 2
		for i := 0; i < len(xf)-1; i++ {
			strokeLine(img, xf[i].x, xf[i].y, xf[i+1].x, xf[i+1].y, sw*scale, stroke)
		}
		if closed && len(xf) > 2 {
			last, first := xf[len(xf)-1], xf[0]
			strokeLine(img, last.x, last.y, first.x, first.y, sw*scale, stroke)
		}
	}
}

type point struct{ x, y float64 }

func ellipsePoints(cx, cy, rx, ry float64, n int) []point {
	pts := make([]point, n)
	for i := 0; i < n; i++ {
		a := 2 * math.Pi * float64(i) / float64(n)
		pts[i] = point{cx + rx*math.Cos(a), cy + ry*math.Sin(a)}
	}
	return pts
}

func fillPolygon(img *image.NRGBA, pts []point, c color.NRGBA) {
	if len(pts) < 3 {
		return
	}
	minY, maxY := pts[0].y, pts[0].y
	for _, p := range pts[1:] {
		if p.y < minY {
			minY = p.y
		}
		if p.y > maxY {
			maxY = p.y
		}
	}
	b := img.Bounds()
	y0 := maxInt(b.Min.Y, int(math.Floor(minY)))
	y1 := minInt(b.Max.Y-1, int(math.Ceil(maxY)))
	for y := y0; y <= y1; y++ {
		var xs []float64
		yy := float64(y) + 0.5
		for i := 0; i < len(pts); i++ {
			j := (i + 1) % len(pts)
			y1p, y2p := pts[i].y, pts[j].y
			if (y1p <= yy && y2p > yy) || (y2p <= yy && y1p > yy) {
				x := pts[i].x + (yy-y1p)*(pts[j].x-pts[i].x)/(y2p-y1p)
				xs = append(xs, x)
			}
		}
		if len(xs) < 2 {
			continue
		}
		// Sort xs
		for i := 1; i < len(xs); i++ {
			for j := i; j > 0 && xs[j] < xs[j-1]; j-- {
				xs[j], xs[j-1] = xs[j-1], xs[j]
			}
		}
		for i := 0; i+1 < len(xs); i += 2 {
			x0 := maxInt(b.Min.X, int(math.Floor(xs[i])))
			x1 := minInt(b.Max.X-1, int(math.Ceil(xs[i+1])))
			for x := x0; x <= x1; x++ {
				blendPixel(img, x, y, c)
			}
		}
	}
}

func strokeLine(img *image.NRGBA, x0, y0, x1, y1, width float64, c color.NRGBA) {
	if width < 1 {
		width = 1
	}
	dx, dy := x1-x0, y1-y0
	length := math.Hypot(dx, dy)
	steps := int(length*2) + 1
	r := width / 2
	b := img.Bounds()
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		cx := x0 + dx*t
		cy := y0 + dy*t
		ix0 := maxInt(b.Min.X, int(math.Floor(cx-r-1)))
		iy0 := maxInt(b.Min.Y, int(math.Floor(cy-r-1)))
		ix1 := minInt(b.Max.X-1, int(math.Ceil(cx+r+1)))
		iy1 := minInt(b.Max.Y-1, int(math.Ceil(cy+r+1)))
		r2 := (r + 0.5) * (r + 0.5)
		for y := iy0; y <= iy1; y++ {
			for x := ix0; x <= ix1; x++ {
				ddx := float64(x) + 0.5 - cx
				ddy := float64(y) + 0.5 - cy
				if ddx*ddx+ddy*ddy <= r2 {
					blendPixel(img, x, y, c)
				}
			}
		}
	}
}

func blendPixel(img *image.NRGBA, x, y int, c color.NRGBA) {
	i := img.PixOffset(x, y)
	sr, sg, sb, sa := float64(c.R), float64(c.G), float64(c.B), float64(c.A)/255
	dr, dg, db, da := float64(img.Pix[i]), float64(img.Pix[i+1]), float64(img.Pix[i+2]), float64(img.Pix[i+3])/255
	outA := sa + da*(1-sa)
	if outA <= 0 {
		return
	}
	img.Pix[i+0] = uint8((sr*sa + dr*da*(1-sa)) / outA)
	img.Pix[i+1] = uint8((sg*sa + dg*da*(1-sa)) / outA)
	img.Pix[i+2] = uint8((sb*sa + db*da*(1-sa)) / outA)
	img.Pix[i+3] = uint8(outA * 255)
}

func parsePath(d string) [][]point {
	if d == "" {
		return nil
	}
	tokens := tokenizePath(d)
	var (
		subpaths [][]point
		cur      []point
		x, y     float64
		startX   float64
		startY   float64
		i        int
		cmd      byte
	)
	nextNums := func(n int) []float64 {
		out := make([]float64, 0, n)
		for len(out) < n && i < len(tokens) {
			v, err := strconv.ParseFloat(tokens[i], 64)
			if err != nil {
				break
			}
			out = append(out, v)
			i++
		}
		return out
	}
	flush := func() {
		if len(cur) > 0 {
			subpaths = append(subpaths, cur)
			cur = nil
		}
	}

	for i < len(tokens) {
		t := tokens[i]
		if len(t) == 1 && strings.ContainsAny(t, "MmLlHhVvCcQqZzSsTtAa") {
			cmd = t[0]
			i++
		} else if cmd == 0 {
			i++
			continue
		}

		rel := cmd >= 'a' && cmd <= 'z'
		switch cmd {
		case 'M', 'm':
			nums := nextNums(2)
			if len(nums) < 2 {
				continue
			}
			flush()
			if rel {
				x += nums[0]
				y += nums[1]
			} else {
				x, y = nums[0], nums[1]
			}
			startX, startY = x, y
			cur = append(cur, point{x, y})
			cmd = map[byte]byte{'M': 'L', 'm': 'l'}[cmd] // subsequent pairs are lines
			for {
				nums = nextNums(2)
				if len(nums) < 2 {
					break
				}
				if rel {
					x += nums[0]
					y += nums[1]
				} else {
					x, y = nums[0], nums[1]
				}
				cur = append(cur, point{x, y})
			}
		case 'L', 'l':
			for {
				nums := nextNums(2)
				if len(nums) < 2 {
					break
				}
				if rel {
					x += nums[0]
					y += nums[1]
				} else {
					x, y = nums[0], nums[1]
				}
				cur = append(cur, point{x, y})
			}
		case 'H', 'h':
			for {
				nums := nextNums(1)
				if len(nums) < 1 {
					break
				}
				if rel {
					x += nums[0]
				} else {
					x = nums[0]
				}
				cur = append(cur, point{x, y})
			}
		case 'V', 'v':
			for {
				nums := nextNums(1)
				if len(nums) < 1 {
					break
				}
				if rel {
					y += nums[0]
				} else {
					y = nums[0]
				}
				cur = append(cur, point{x, y})
			}
		case 'C', 'c':
			for {
				nums := nextNums(6)
				if len(nums) < 6 {
					break
				}
				var x1, y1, x2, y2, x3, y3 float64
				if rel {
					x1, y1 = x+nums[0], y+nums[1]
					x2, y2 = x+nums[2], y+nums[3]
					x3, y3 = x+nums[4], y+nums[5]
				} else {
					x1, y1, x2, y2, x3, y3 = nums[0], nums[1], nums[2], nums[3], nums[4], nums[5]
				}
				cur = append(cur, sampleCubic(x, y, x1, y1, x2, y2, x3, y3)...)
				x, y = x3, y3
			}
		case 'Q', 'q':
			for {
				nums := nextNums(4)
				if len(nums) < 4 {
					break
				}
				var x1, y1, x2, y2 float64
				if rel {
					x1, y1 = x+nums[0], y+nums[1]
					x2, y2 = x+nums[2], y+nums[3]
				} else {
					x1, y1, x2, y2 = nums[0], nums[1], nums[2], nums[3]
				}
				cur = append(cur, sampleQuad(x, y, x1, y1, x2, y2)...)
				x, y = x2, y2
			}
		case 'Z', 'z':
			cur = append(cur, point{startX, startY})
			x, y = startX, startY
			flush()
		default:
			// Unsupported command (A/S/T etc.): skip one number pair best-effort.
			_ = nextNums(2)
		}
	}
	flush()
	return subpaths
}

func sampleCubic(x0, y0, x1, y1, x2, y2, x3, y3 float64) []point {
	n := 16
	pts := make([]point, 0, n)
	for i := 1; i <= n; i++ {
		t := float64(i) / float64(n)
		u := 1 - t
		x := u*u*u*x0 + 3*u*u*t*x1 + 3*u*t*t*x2 + t*t*t*x3
		y := u*u*u*y0 + 3*u*u*t*y1 + 3*u*t*t*y2 + t*t*t*y3
		pts = append(pts, point{x, y})
	}
	return pts
}

func sampleQuad(x0, y0, x1, y1, x2, y2 float64) []point {
	n := 12
	pts := make([]point, 0, n)
	for i := 1; i <= n; i++ {
		t := float64(i) / float64(n)
		u := 1 - t
		x := u*u*x0 + 2*u*t*x1 + t*t*x2
		y := u*u*y0 + 2*u*t*y1 + t*t*y2
		pts = append(pts, point{x, y})
	}
	return pts
}

func tokenizePath(d string) []string {
	var tokens []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(d); i++ {
		c := d[i]
		switch {
		case c == ',' || c == ' ' || c == '\t' || c == '\n' || c == '\r':
			flush()
		case (c >= 'A' && c <= 'Z' && c != 'E') || (c >= 'a' && c <= 'z' && c != 'e'):
			flush()
			tokens = append(tokens, string(c))
		case c == '-' || c == '+':
			// Sign starts a new number unless mid-exponent.
			if cur.Len() > 0 {
				flush()
			}
			cur.WriteByte(c)
		case c == '.' && strings.Contains(cur.String(), "."):
			flush()
			cur.WriteByte(c)
		default:
			cur.WriteByte(c)
		}
	}
	flush()
	return tokens
}

func parsePoints(s string) []point {
	nums := splitNumbers(s)
	pts := make([]point, 0, len(nums)/2)
	for i := 0; i+1 < len(nums); i += 2 {
		pts = append(pts, point{nums[i], nums[i+1]})
	}
	return pts
}

func splitNumbers(s string) []float64 {
	s = strings.ReplaceAll(s, ",", " ")
	fields := strings.Fields(s)
	out := make([]float64, 0, len(fields))
	for _, f := range fields {
		v, err := strconv.ParseFloat(f, 64)
		if err == nil {
			out = append(out, v)
		}
	}
	return out
}

func parseLength(s string, fallback float64) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	s = strings.TrimSuffix(s, "px")
	s = strings.TrimSuffix(s, "pt")
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return fallback
	}
	return v
}

func parseFloat(s string, fallback float64) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return fallback
	}
	return v
}

func parseOpacity(s string, fallback float64) float64 {
	if s == "" {
		return fallback
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return fallback
	}
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func styleHas(style, key string) bool {
	return styleValue(style, key) != ""
}

func styleValue(style, key string) string {
	for _, part := range strings.Split(style, ";") {
		kv := strings.SplitN(part, ":", 2)
		if len(kv) != 2 {
			continue
		}
		if strings.TrimSpace(kv[0]) == key {
			return strings.TrimSpace(kv[1])
		}
	}
	return ""
}

func parsePaint(attr, style, key string) (color.NRGBA, bool) {
	v := attr
	if v == "" {
		v = styleValue(style, key)
	}
	if v == "" {
		if key == "fill" {
			return color.NRGBA{A: 255}, true // SVG default fill is black
		}
		return color.NRGBA{}, false
	}
	if v == "none" {
		return color.NRGBA{}, false
	}
	c, ok := parseColor(v)
	return c, ok
}

func parseColor(s string) (color.NRGBA, bool) {
	s = strings.TrimSpace(strings.ToLower(s))
	if named, ok := namedColors[s]; ok {
		return named, true
	}
	if strings.HasPrefix(s, "#") {
		h := s[1:]
		switch len(h) {
		case 3:
			r := hexNibble(h[0])*17
			g := hexNibble(h[1])*17
			b := hexNibble(h[2])*17
			return color.NRGBA{R: r, G: g, B: b, A: 255}, true
		case 6:
			r, _ := strconv.ParseUint(h[0:2], 16, 8)
			g, _ := strconv.ParseUint(h[2:4], 16, 8)
			b, _ := strconv.ParseUint(h[4:6], 16, 8)
			return color.NRGBA{R: uint8(r), G: uint8(g), B: uint8(b), A: 255}, true
		case 8:
			r, _ := strconv.ParseUint(h[0:2], 16, 8)
			g, _ := strconv.ParseUint(h[2:4], 16, 8)
			b, _ := strconv.ParseUint(h[4:6], 16, 8)
			a, _ := strconv.ParseUint(h[6:8], 16, 8)
			return color.NRGBA{R: uint8(r), G: uint8(g), B: uint8(b), A: uint8(a)}, true
		}
	}
	if strings.HasPrefix(s, "rgb(") && strings.HasSuffix(s, ")") {
		parts := strings.Split(s[4:len(s)-1], ",")
		if len(parts) == 3 {
			r := parseColorComp(parts[0])
			g := parseColorComp(parts[1])
			b := parseColorComp(parts[2])
			return color.NRGBA{R: r, G: g, B: b, A: 255}, true
		}
	}
	if strings.HasPrefix(s, "rgba(") && strings.HasSuffix(s, ")") {
		parts := strings.Split(s[5:len(s)-1], ",")
		if len(parts) == 4 {
			r := parseColorComp(parts[0])
			g := parseColorComp(parts[1])
			b := parseColorComp(parts[2])
			a := parseOpacity(strings.TrimSpace(parts[3]), 1)
			return color.NRGBA{R: r, G: g, B: b, A: uint8(a * 255)}, true
		}
	}
	return color.NRGBA{}, false
}

func parseColorComp(s string) uint8 {
	s = strings.TrimSpace(s)
	if strings.HasSuffix(s, "%") {
		v, _ := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
		return uint8(clamp(v*255/100, 0, 255))
	}
	v, _ := strconv.ParseFloat(s, 64)
	return uint8(clamp(v, 0, 255))
}

func hexNibble(c byte) uint8 {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10
	}
	return 0
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

var namedColors = map[string]color.NRGBA{
	"black":   {A: 255},
	"white":   {R: 255, G: 255, B: 255, A: 255},
	"red":     {R: 255, A: 255},
	"green":   {G: 128, A: 255},
	"blue":    {B: 255, A: 255},
	"yellow":  {R: 255, G: 255, A: 255},
	"cyan":    {G: 255, B: 255, A: 255},
	"magenta": {R: 255, B: 255, A: 255},
	"gray":    {R: 128, G: 128, B: 128, A: 255},
	"grey":    {R: 128, G: 128, B: 128, A: 255},
	"orange":  {R: 255, G: 165, A: 255},
	"purple":  {R: 128, B: 128, A: 255},
	"navy":    {B: 128, A: 255},
	"teal":    {G: 128, B: 128, A: 255},
	"silver":  {R: 192, G: 192, B: 192, A: 255},
	"maroon":  {R: 128, A: 255},
	"olive":   {R: 128, G: 128, A: 255},
	"lime":    {G: 255, A: 255},
	"aqua":    {G: 255, B: 255, A: 255},
	"fuchsia": {R: 255, B: 255, A: 255},
}
