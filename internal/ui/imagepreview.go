package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"strings"

	_ "golang.org/x/image/webp"

	"liveprobe/internal/model"
)

type decodedPreview struct {
	img image.Image
	err error
	sig string
}

// previewItem is one renderable frame: a whole image or a tile of a thumbnail sprite.
type previewItem struct {
	Frame      model.PreviewFrame
	TileIndex  int
	TileTotal  int
	SourceTile int // index into preview frame
}

func previewSig(p model.PreviewFrame) string {
	n := len(p.Data)
	if n > 16 {
		n = 16
	}
	return fmt.Sprintf("%d:%x", len(p.Data), p.Data[:n])
}

func (m *Model) previewItems() []previewItem {
	if !m.haveSnap || len(m.snap.Previews) == 0 {
		return nil
	}
	items := make([]previewItem, 0, len(m.snap.Previews))
	for fi := range m.snap.Previews {
		p := m.snap.Previews[fi]
		if p.Kind == "text" {
			items = append(items, previewItem{Frame: p, TileTotal: 1})
			continue
		}
		cols, rows := p.TileCols, p.TileRows
		if cols > 1 && rows > 1 {
			total := cols * rows
			if total > 256 {
				total = 256
			}
			for t := 0; t < total; t++ {
				items = append(items, previewItem{Frame: p, TileIndex: t, TileTotal: total})
				if len(items) >= 512 {
					break
				}
			}
		} else {
			items = append(items, previewItem{Frame: p, TileTotal: 1})
		}
		if len(items) >= 512 {
			break
		}
	}
	return items
}

func (m *Model) previewGridDims(bodyH int) (cols, rows int) {
	gridH := bodyH - 1
	if gridH < 4 {
		gridH = 4
	}
	switch m.previewLayout {
	case 1:
		cols, rows = 1, 1
	case 2:
		if m.width >= 64 {
			cols, rows = 2, 1
		} else {
			cols, rows = 1, 2
		}
	default: // 4 cells requested
		if m.width >= 72 && gridH >= 12 {
			cols, rows = 2, 2
		} else if m.width >= 64 && gridH >= 8 {
			cols, rows = 2, 1
		} else if gridH >= 10 {
			cols, rows = 1, 2
		} else {
			cols, rows = 1, 1
		}
	}
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	return cols, rows
}

func (m *Model) previewZoomedItem() *previewItem {
	items := m.previewItems()
	if len(items) == 0 {
		return nil
	}
	bodyH := m.height - 6
	if bodyH < 4 {
		bodyH = 4
	}
	cols, rows := m.previewGridDims(bodyH)
	perPage := cols * rows
	if perPage < 1 {
		perPage = 1
	}
	pages := (len(items) + perPage - 1) / perPage
	if m.previewPage >= pages {
		m.previewPage = pages - 1
	}
	if m.previewPage < 0 {
		m.previewPage = 0
	}
	focus := clamp(m.previewFocus, 0, perPage-1)
	idx := m.previewPage*perPage + focus
	if idx < 0 || idx >= len(items) {
		return nil
	}
	it := items[idx]
	return &it
}

func (m *Model) decodePreview(p model.PreviewFrame) (image.Image, error) {
	if m.previewDecodeCache == nil {
		m.previewDecodeCache = map[string]*decodedPreview{}
	}
	sig := previewSig(p)
	if d, ok := m.previewDecodeCache[p.ID]; ok && d.sig == sig {
		return d.img, d.err
	}
	if len(p.Data) == 0 {
		d := &decodedPreview{err: fmt.Errorf("image bytes unavailable (not included in JSON export)"), sig: sig}
		m.previewDecodeCache[p.ID] = d
		return nil, d.err
	}
	img, _, err := image.Decode(bytes.NewReader(p.Data))
	m.previewDecodeCache[p.ID] = &decodedPreview{img: img, err: err, sig: sig}
	return img, err
}

// previewCrop computes the tile rectangle for a tiled thumbnail sprite.
func previewCrop(b image.Rectangle, cols, rows, idx int) image.Rectangle {
	if cols <= 1 || rows <= 1 {
		return b
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= cols*rows {
		idx = cols*rows - 1
	}
	c := idx % cols
	r := idx / cols
	x0 := b.Min.X + c*b.Dx()/cols
	x1 := b.Min.X + (c+1)*b.Dx()/cols
	y0 := b.Min.Y + r*b.Dy()/rows
	y1 := b.Min.Y + (r+1)*b.Dy()/rows
	if x1 <= x0 {
		x1 = x0 + 1
	}
	if y1 <= y0 {
		y1 = y0 + 1
	}
	return image.Rect(x0, y0, x1, y1).Intersect(b)
}

type rgb8 struct{ r, g, b uint8 }

func samplePreviewRegion(img image.Image, x0, y0, x1, y1 int) rgb8 {
	b := img.Bounds()
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	if y1 > b.Max.Y {
		y1 = b.Max.Y
	}
	if x1 <= x0 || y1 <= y0 {
		return rgb8{}
	}
	dx, dy := x1-x0, y1-y0
	stepX := dx / 3
	if stepX < 1 {
		stepX = 1
	}
	stepY := dy / 3
	if stepY < 1 {
		stepY = 1
	}
	var sr, sg, sb, n float64
	for y := y0; y < y1; y += stepY {
		for x := x0; x < x1; x += stepX {
			r16, g16, b16, a16 := img.At(x, y).RGBA()
			a := float64(a16) / 65535.0
			// Composite over the dark UI background so transparent pixels stay dark.
			r := float64(r16) / 257.0
			g := float64(g16) / 257.0
			bb := float64(b16) / 257.0
			if a < 0.999 {
				r = r*a + 11*(1-a)
				g = g*a + 18*(1-a)
				bb = bb*a + 32*(1-a)
			}
			sr += r
			sg += g
			sb += bb
			n++
		}
	}
	if n == 0 {
		return rgb8{}
	}
	return rgb8{uint8(math.Round(sr / n)), uint8(math.Round(sg / n)), uint8(math.Round(sb / n))}
}

func previewFit(cropW, cropH, innerW, innerH int) (cols, rows int) {
	if innerW < 1 || innerH < 1 || cropW < 1 || cropH < 1 {
		return 0, 0
	}
	aspect := float64(cropW) / float64(cropH)
	cols = innerW
	pixH := int(math.Round(float64(cols) / aspect))
	if pixH > innerH*2 {
		pixH = innerH * 2
		cols = int(math.Round(float64(pixH) * aspect))
	}
	if cols < 1 {
		cols = 1
	}
	if cols > innerW {
		cols = innerW
	}
	rows = (pixH + 1) / 2
	if rows < 1 {
		rows = 1
	}
	if rows > innerH {
		rows = innerH
	}
	return cols, rows
}

func renderImageLines(img image.Image, crop image.Rectangle, cols, rows int, colorOn bool) []string {
	if img == nil || cols < 1 || rows < 1 {
		return nil
	}
	if crop.Empty() {
		crop = img.Bounds()
	}
	out := make([]string, rows)
	if !colorOn {
		const ramp = " .:-=+*#%@"
		for ty := 0; ty < rows; ty++ {
			var b strings.Builder
			for tx := 0; tx < cols; tx++ {
				x0 := crop.Min.X + tx*crop.Dx()/cols
				x1 := crop.Min.X + (tx+1)*crop.Dx()/cols
				if x1 <= x0 {
					x1 = x0 + 1
				}
				y0 := crop.Min.Y + ty*crop.Dy()/rows
				y1 := crop.Min.Y + (ty+1)*crop.Dy()/rows
				if y1 <= y0 {
					y1 = y0 + 1
				}
				c := samplePreviewRegion(img, x0, y0, x1, y1)
				lum := (0.2126*float64(c.r) + 0.7152*float64(c.g) + 0.0722*float64(c.b)) / 255.0
				idx := int(math.Round(lum * float64(len(ramp)-1)))
				if idx < 0 {
					idx = 0
				}
				if idx >= len(ramp) {
					idx = len(ramp) - 1
				}
				b.WriteByte(ramp[idx])
			}
			out[ty] = b.String()
		}
		return out
	}
	pixRows := rows * 2
	for ty := 0; ty < rows; ty++ {
		var b strings.Builder
		for tx := 0; tx < cols; tx++ {
			x0 := crop.Min.X + tx*crop.Dx()/cols
			x1 := crop.Min.X + (tx+1)*crop.Dx()/cols
			if x1 <= x0 {
				x1 = x0 + 1
			}
			yt0 := crop.Min.Y + (ty*2)*crop.Dy()/pixRows
			yt1 := crop.Min.Y + (ty*2+1)*crop.Dy()/pixRows
			yb0 := crop.Min.Y + (ty*2+1)*crop.Dy()/pixRows
			yb1 := crop.Min.Y + (ty*2+2)*crop.Dy()/pixRows
			if yt1 <= yt0 {
				yt1 = yt0 + 1
			}
			if yb1 <= yb0 {
				yb1 = yb0 + 1
			}
			top := samplePreviewRegion(img, x0, yt0, x1, yt1)
			bot := samplePreviewRegion(img, x0, yb0, x1, yb1)
			fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm▀", top.r, top.g, top.b, bot.r, bot.g, bot.b)
		}
		b.WriteString("\x1b[0m")
		out[ty] = b.String()
	}
	return out
}

type previewRenderKey struct {
	id      string
	sig     string
	tileIdx int
	cols    int
	rows    int
	colorOn bool
}

func (m *Model) renderPreviewItem(it previewItem, innerW, innerH int, colorOn bool) ([]string, error) {
	img, err := m.decodePreview(it.Frame)
	if err != nil {
		return nil, err
	}
	bounds := img.Bounds()
	crop := previewCrop(bounds, it.Frame.TileCols, it.Frame.TileRows, it.SourceTile)
	cols, rows := previewFit(crop.Dx(), crop.Dy(), innerW, innerH)
	if cols < 1 || rows < 1 {
		return nil, fmt.Errorf("preview area too small")
	}
	key := previewRenderKey{id: it.Frame.ID, sig: previewSig(it.Frame), tileIdx: it.SourceTile, cols: cols, rows: rows, colorOn: colorOn}
	if m.previewRenderCache == nil {
		m.previewRenderCache = map[previewRenderKey][]string{}
	}
	if lines, ok := m.previewRenderCache[key]; ok {
		return padPreviewLines(lines, innerW, innerH), nil
	}
	lines := renderImageLines(img, crop, cols, rows, colorOn)
	if len(m.previewRenderCache) > 256 {
		m.previewRenderCache = map[previewRenderKey][]string{}
	}
	m.previewRenderCache[key] = lines
	return padPreviewLines(lines, innerW, innerH), nil
}

func padPreviewLines(lines []string, innerW, innerH int) []string {
	out := make([]string, 0, innerH)
	topPad := 0
	if len(lines) < innerH {
		topPad = (innerH - len(lines)) / 2
	}
	for i := 0; i < topPad; i++ {
		out = append(out, "")
	}
	for _, l := range lines {
		w := swidth(l)
		left := 0
		if w < innerW {
			left = (innerW - w) / 2
		}
		out = append(out, strings.Repeat(" ", left)+l)
	}
	for len(out) < innerH {
		out = append(out, "")
	}
	if len(out) > innerH {
		out = out[:innerH]
	}
	return out
}

func previewItemLabel(it previewItem) string {
	f := it.Frame
	name := f.VariantName
	if name == "" {
		name = "preview"
	}
	if f.Sequence > 0 {
		name += fmt.Sprintf(" #%d", f.Sequence)
	}
	if it.TileTotal > 1 {
		name += fmt.Sprintf(" · tile %d/%d", it.TileIndex+1, it.TileTotal)
	}
	if f.Label != "" {
		name += " · " + f.Label
	}
	return name
}

func previewMimeShort(mime string) string {
	mime = strings.ToLower(strings.TrimSpace(mime))
	mime = strings.TrimPrefix(mime, "image/")
	if mime == "" {
		return "IMG"
	}
	return strings.ToUpper(mime)
}

var _ = color.RGBA{}
