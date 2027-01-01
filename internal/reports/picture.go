package reports

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // posters
	_ "image/jpeg"
	"image/png"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// The report picture is what chat channels show instead of the text summary.
// It is drawn here, without a browser, from the same view as the email. It is
// a digest: long lists are cut so it stays readable in a chat window.

// ErrPictureText means a title or name uses a script the built-in fonts cannot
// draw. The report is then sent as text, which has no such limit.
var ErrPictureText = errors.New("the report contains characters that the picture's fonts cannot show")

// Picture geometry in layout pixels; the image has picScale times as many.
const (
	picScale     = 2
	picWidth     = 860
	picPad       = 32
	picGap       = 28 // between two columns
	picInner     = picWidth - 2*picPad
	picHalf      = (picInner - picGap) / 2
	picRow       = 28
	picPosterRow = 66
	picPosterW   = 38
	picPosterH   = 57
	picMaxHeight = 4500 // Telegram allows 10 000 pixels for width and height together
)

var (
	picInk    = color.RGBA{0x1c, 0x22, 0x30, 0xff}
	picBody   = color.RGBA{0x4a, 0x52, 0x63, 0xff}
	picMuted  = color.RGBA{0x68, 0x70, 0x82, 0xff}
	picLine   = color.RGBA{0xe1, 0xe4, 0xea, 0xff}
	picTile   = color.RGBA{0xf6, 0xf7, 0xfa, 0xff}
	picTrack  = color.RGBA{0xe8, 0xeb, 0xf2, 0xff}
	picAccent = color.RGBA{0x3d, 0x6b, 0xff, 0xff}
)

//go:embed assets/fonts/HankenGrotesk-Regular.ttf
var fontRegular []byte

//go:embed assets/fonts/HankenGrotesk-SemiBold.ttf
var fontSemiBold []byte

//go:embed assets/fonts/HankenGrotesk-Bold.ttf
var fontBold []byte

type weight int

const (
	regular weight = iota
	semibold
	bold
)

// picFonts holds each weight and its fallback, which adds Greek and Cyrillic.
var picFonts = sync.OnceValues(func() ([3][2]*opentype.Font, error) {
	var out [3][2]*opentype.Font
	for w, src := range [3][2][]byte{{fontRegular, goregular.TTF}, {fontSemiBold, gobold.TTF}, {fontBold, gobold.TTF}} {
		for i, b := range src {
			f, err := opentype.Parse(b)
			if err != nil {
				return out, err
			}
			out[w][i] = f
		}
	}
	return out, nil
})

type faceKey struct {
	w    weight
	size float64
	alt  int
}

// canvas draws a picture. With img nil it only measures, so the layout runs
// once to learn the height and once to draw.
type canvas struct {
	img     *image.RGBA
	fonts   [3][2]*opentype.Font
	faces   map[faceKey]font.Face
	buf     sfnt.Buffer
	missing bool
}

func (c *canvas) face(w weight, size float64, alt int) font.Face {
	k := faceKey{w, size, alt}
	if f := c.faces[k]; f != nil {
		return f
	}
	f, err := opentype.NewFace(c.fonts[w][alt], &opentype.FaceOptions{Size: size * picScale, DPI: 72, Hinting: font.HintingNone})
	if err != nil { // only for impossible sizes
		panic(err)
	}
	c.faces[k] = f
	return f
}

type run struct {
	text string
	alt  int
}

// runs splits s by the font that can draw it. Emoji and other symbols without
// a glyph are left out; a letter or digit without one sets c.missing.
func (c *canvas) runs(w weight, s string) []run {
	var out []run
	for _, r := range s {
		if unicode.IsSpace(r) {
			r = ' '
		}
		alt := -1
		for i, f := range c.fonts[w] {
			if g, err := f.GlyphIndex(&c.buf, r); err == nil && g != 0 {
				alt = i
				break
			}
		}
		if alt < 0 {
			if unicode.IsLetter(r) || unicode.IsNumber(r) {
				c.missing = true
			}
			continue
		}
		if n := len(out); n > 0 && out[n-1].alt == alt {
			out[n-1].text += string(r)
		} else {
			out = append(out, run{string(r), alt})
		}
	}
	return out
}

func (c *canvas) width(w weight, size float64, s string) float64 {
	var adv fixed.Int26_6
	for _, r := range c.runs(w, s) {
		adv += font.MeasureString(c.face(w, size, r.alt), r.text)
	}
	return float64(adv) / 64 / picScale
}

// fit shortens s with an ellipsis until it is at most max wide.
func (c *canvas) fit(w weight, size float64, s string, max float64) string {
	s = strings.Join(strings.Fields(s), " ")
	if c.width(w, size, s) <= max {
		return s
	}
	r := []rune(s)
	lo, hi := 0, len(r)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if c.width(w, size, strings.TrimRight(string(r[:mid]), " ")+"…") <= max {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return strings.TrimRight(string(r[:lo]), " ") + "…"
}

// text draws s with its baseline at y and returns its width.
func (c *canvas) text(x, y float64, w weight, size float64, col color.Color, s string) float64 {
	if c.img != nil {
		d := font.Drawer{Dst: c.img, Src: image.NewUniform(col), Dot: fixed.Point26_6{X: fixed.Int26_6(x * picScale * 64), Y: fixed.Int26_6(y * picScale * 64)}}
		for _, r := range c.runs(w, s) {
			d.Face = c.face(w, size, r.alt)
			d.DrawString(r.text)
		}
	}
	return c.width(w, size, s)
}

func (c *canvas) textRight(right, y float64, w weight, size float64, col color.Color, s string) {
	c.text(right-c.width(w, size, s), y, w, size, col, s)
}

// paragraph wraps s at max and returns the y below it.
func (c *canvas) paragraph(x, y, max, size float64, col color.Color, s string) float64 {
	line := ""
	flush := func() {
		if line != "" {
			c.text(x, y+size, regular, size, col, c.fit(regular, size, line, max))
			y += size * 1.45
			line = ""
		}
	}
	for _, word := range strings.Fields(s) {
		next := strings.TrimSpace(line + " " + word)
		if line != "" && c.width(regular, size, next) > max {
			flush()
			next = word
		}
		line = next
	}
	flush()
	return y
}

func (c *canvas) rect(x, y, w, h float64, col color.Color) {
	if c.img != nil {
		r := image.Rect(int(x*picScale+.5), int(y*picScale+.5), int((x+w)*picScale+.5), int((y+h)*picScale+.5))
		draw.Draw(c.img, r, image.NewUniform(col), image.Point{}, draw.Src)
	}
}

// rounded fills a rectangle; tl and br are the radii of the upper and lower
// corners.
func (c *canvas) rounded(x, y, w, h, top, bottom float64, col color.Color) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	top, bottom = min(top, w/2, h/2), min(bottom, w/2, h/2)
	b := c.img.Bounds()
	z := vector.NewRasterizer(b.Dx(), b.Dy())
	p := func(px, py float64) (float32, float32) { return float32(px * picScale), float32(py * picScale) }
	move := func(px, py float64) { a, b := p(px, py); z.MoveTo(a, b) }
	line := func(px, py float64) { a, b := p(px, py); z.LineTo(a, b) }
	curve := func(cx, cy, px, py float64) {
		a, b := p(cx, cy)
		d, e := p(px, py)
		z.QuadTo(a, b, d, e)
	}
	move(x+top, y)
	line(x+w-top, y)
	curve(x+w, y, x+w, y+top)
	line(x+w, y+h-bottom)
	curve(x+w, y+h, x+w-bottom, y+h)
	line(x+bottom, y+h)
	curve(x, y+h, x, y+h-bottom)
	line(x, y+top)
	curve(x, y, x+top, y)
	z.ClosePath()
	z.Draw(c.img, b, image.NewUniform(col), image.Point{})
}

func (c *canvas) image(x, y, w, h float64, src image.Image) {
	if c.img == nil {
		return
	}
	// Fill the box and cut what is over, so posters of any shape line up.
	sb := src.Bounds()
	want := w / h
	if got := float64(sb.Dx()) / float64(sb.Dy()); got > want {
		cut := int(float64(sb.Dx()) - float64(sb.Dy())*want)
		sb.Min.X += cut / 2
		sb.Max.X -= cut - cut/2
	} else {
		cut := int(float64(sb.Dy()) - float64(sb.Dx())/want)
		sb.Min.Y += cut / 2
		sb.Max.Y -= cut - cut/2
	}
	draw.CatmullRom.Scale(c.img, image.Rect(int(x*picScale), int(y*picScale), int((x+w)*picScale), int((y+h)*picScale)), src, sb, draw.Over, nil)
}

// ---------------------------------------------------------------- layout

// picBlock is a part of the picture that fits half its width.
type picBlock struct {
	title string // section heading; empty for a further table of the section
	table viewTable
	more  bool // rows were left out of a list that is not a "top N"
	full  bool
}

// RenderPicture draws d as a PNG.
func RenderPicture(d *Data) ([]byte, error) {
	fonts, err := picFonts()
	if err != nil {
		return nil, err
	}
	v := buildView(d, LogoDataURI)
	posters := d.decodePosters()
	c := &canvas{fonts: fonts, faces: map[faceKey]font.Face{}}
	h := d.drawPicture(c, v, posters)
	if c.missing {
		return nil, ErrPictureText
	}
	if h > picMaxHeight {
		return nil, fmt.Errorf("the report picture would be %.0f pixels high", h*picScale)
	}
	c.img = image.NewRGBA(image.Rect(0, 0, picWidth*picScale, int(h*picScale)))
	draw.Draw(c.img, c.img.Bounds(), image.White, image.Point{}, draw.Src)
	d.drawPicture(c, v, posters)
	var b bytes.Buffer
	if err := png.Encode(&b, c.img); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// decodePosters decodes the fetched thumbnails, by their source in the view.
// The size is checked first, so a small file cannot unpack into a huge image.
func (d *Data) decodePosters() map[string]image.Image {
	out := map[string]image.Image{}
	for _, p := range d.posters {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(p.Data))
		if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 1000 || cfg.Height > 2000 {
			continue
		}
		if im, _, err := image.Decode(bytes.NewReader(p.Data)); err == nil {
			out[string(p.dataURI())] = im
		}
	}
	return out
}

var picLogo = sync.OnceValue(func() image.Image {
	im, err := png.Decode(bytes.NewReader(logoPNG))
	if err != nil {
		return nil
	}
	return im
})

func (d *Data) drawPicture(c *canvas, v *view, posters map[string]image.Image) (height float64) {
	x, y := float64(picPad), float64(picPad)
	if d.Branding.ShowLogo {
		if im := picLogo(); im != nil {
			c.image(picWidth-picPad-140, y, 140, 25, im)
		}
	}
	c.text(x, y+20, bold, 26, picInk, c.fit(bold, 26, v.Title, picInner-150))
	y += 46
	w := c.text(x, y, semibold, 15, picBody, v.PeriodLabel)
	c.text(x+w+6, y, regular, 15, picMuted, c.fit(regular, 15, "("+v.Timezone+")  ·  "+v.ServersText, picInner-w-6))
	y += 6

	rows := 5
	if len(v.Sections) == 1 {
		rows = 10
	}
	var blocks []picBlock
	var notes []string
	for _, s := range v.Sections {
		heading := s.Title
		if s.ID == SecTrend {
			heading = "Plays per " + strings.ToLower(bucketHeading(d.Trend.Bucket))
		}
		if s.ID == SecTrend || len(s.StatRows) > 0 {
			y = c.heading(x, y, picInner, heading)
			if s.ID != SecBandwidth {
				heading = ""
			}
		}
		for _, r := range s.StatRows {
			y = c.stats(x, y, r)
		}
		if s.ID == SecTrend {
			y = d.drawTrend(c, x, y)
			continue
		}
		for _, t := range s.Tables {
			b := picBlock{title: heading, table: t}
			if n := len(t.Rows); n > rows {
				b.table.Rows = t.Rows[:rows]
				if s.ID == SecRecentlyAdded || s.ID == SecBandwidth || s.ID == SecAvailability {
					b.more = true
				}
			}
			blocks = append(blocks, b)
			if t.Caption != "" && s.ID != SecRecentlyAdded {
				heading = ""
			}
		}
		if len(s.Tables) == 0 && len(s.StatRows) == 0 && len(s.Paras) > 0 {
			blocks = append(blocks, picBlock{title: heading, table: viewTable{Empty: s.Paras[0]}})
		} else if s.ID == SecRecentlyAdded || s.ID == SecSummary {
			for _, p := range s.Paras {
				if !strings.HasSuffix(p, listedSuffix) {
					notes = append(notes, p)
				}
			}
		}
	}
	if n := len(blocks); n%2 == 1 {
		blocks[n-1].full = true
	}
	for i := 0; i < len(blocks); {
		if blocks[i].full {
			y = c.block(x, y, picInner, blocks[i], posters)
			i++
			continue
		}
		a := c.block(x, y, picHalf, blocks[i], posters)
		b := c.block(x+picHalf+picGap, y, picHalf, blocks[i+1], posters)
		y = max(a, b)
		i += 2
	}
	if len(notes) > 0 {
		y += 10
		for _, n := range notes[:min(len(notes), 4)] {
			y = c.paragraph(x, y, picInner, 12.5, picMuted, n) + 2
		}
	}
	if len(v.Footer) > 0 {
		y += 18
		c.rect(x, y, picInner, 1, picLine)
		y += 10
		for _, l := range v.Footer {
			y = c.paragraph(x, y, picInner, 13, picBody, l) + 2
		}
	}
	return y + picPad - 6
}

func (c *canvas) heading(x, y, w float64, s string) float64 {
	y += 34
	c.text(x, y, bold, 17, picInk, c.fit(bold, 17, s, w))
	return y + 14
}

func (c *canvas) stats(x, y float64, r []viewStat) float64 {
	const gap, h = 10.0, 78.0
	w := (picInner - 2*gap) / 3
	for i, s := range r {
		tx := x + float64(i)*(w+gap)
		c.rounded(tx, y, w, h, 8, 8, picTile)
		c.text(tx+14, y+21, regular, 13, picBody, c.fit(regular, 13, s.Label, w-28))
		c.text(tx+14, y+46, bold, 23, picInk, c.fit(bold, 23, s.Value, w-28))
		c.text(tx+14, y+66, regular, 12.5, picMuted, c.fit(regular, 12.5, s.Sub, w-28))
	}
	return y + h + gap
}

// drawTrend draws plays per day or hour as columns. The email's table would
// take most of the picture.
func (d *Data) drawTrend(c *canvas, x, y float64) float64 {
	const chart = 120.0
	pts := d.Trend.Points
	var most int64
	for _, p := range pts {
		most = max(most, p.Plays)
	}
	if most == 0 {
		return c.paragraph(x, y, picInner, 14, picMuted, "No data.")
	}
	loc := d.loc()
	slot := float64(picInner) / float64(len(pts))
	w := min(slot*0.7, 64)
	// Label every column when there is room, else every few and the highest.
	every := 1
	for slot*float64(every) < 48 {
		every++
	}
	labelled := false
	y += 14
	for i, p := range pts {
		cx := x + slot*(float64(i)+.5)
		h := float64(p.Plays) / float64(most) * chart
		if p.Plays > 0 {
			c.rounded(cx-w/2, y+chart-max(h, 2), w, max(h, 2), 4, 0, picAccent)
		}
		if every == 1 || (p.Plays == most && !labelled) {
			labelled = labelled || p.Plays == most
			s := fmtInt(p.Plays)
			c.text(cx-c.width(semibold, 13, s)/2, y+chart-h-5, semibold, 13, picInk, s)
		}
		if i%every == 0 {
			format := "2 Jan"
			if d.Trend.Bucket == "hour" {
				format = "15:04"
			} else if every == 1 && slot > 80 {
				format = "Mon 2 Jan"
			}
			s := time.UnixMilli(p.T).In(loc).Format(format)
			c.text(cx-c.width(regular, 12.5, s)/2, y+chart+18, regular, 12.5, picMuted, s)
		}
	}
	c.rect(x, y+chart, picInner, 1, picLine)
	return y + chart + 24
}

// block draws one table under its heading.
func (c *canvas) block(x, y, w float64, b picBlock, posters map[string]image.Image) float64 {
	head := b.title
	if b.table.Caption != "" {
		if head != "" {
			head += " · "
		}
		head += b.table.Caption
	}
	y = c.heading(x, y, w, head)
	t := b.table
	if len(t.Rows) == 0 {
		return c.paragraph(x, y, w, 14, picMuted, t.Empty)
	}
	// Numbers get the width they need, text shares the rest.
	const size, gap = 14.0, 14.0
	cols := make([]float64, len(t.Head))
	rest, texts := w-gap*float64(len(cols)-1), 0.0
	flexible := func(i int) bool { return t.Head[i].Align != "right" && t.Head[i].Text != "#" }
	for i, h := range t.Head {
		if flexible(i) {
			texts++
			continue
		}
		cols[i] = c.width(semibold, 12.5, h.Text)
		for _, r := range t.Rows {
			cols[i] = max(cols[i], c.width(regular, size, r[i].Text))
		}
		rest -= cols[i]
	}
	for i := range cols {
		if flexible(i) {
			cols[i] = rest / texts
		}
	}
	cx := x
	for i, h := range t.Head {
		if h.Align == "right" {
			c.textRight(cx+cols[i], y+12, semibold, 12.5, picMuted, h.Text)
		} else {
			c.text(cx, y+12, semibold, 12.5, picMuted, h.Text)
		}
		cx += cols[i] + gap
	}
	y += 20
	c.rect(x, y, w, 1, picLine)
	rh := float64(picRow)
	for _, r := range t.Rows {
		if posters[string(r[0].Img)] != nil {
			rh = picPosterRow // every row, so titles line up
		}
	}
	for _, r := range t.Rows {
		base := y + rh/2 + 5
		cx = x
		for i, cell := range r {
			switch {
			case cell.IsBar:
				c.rounded(cx, y+rh/2-4, cols[i], 8, 4, 4, picTrack)
				c.rounded(cx, y+rh/2-4, max(cols[i]*float64(cell.Bar)/100, 4), 8, 4, 4, picAccent)
			case cell.Align == "right":
				col := color.Color(picInk)
				if t.Head[i].Text == "#" {
					col = picMuted
				}
				c.textRight(cx+cols[i], base, regular, size, col, cell.Text)
			default:
				tx, room := cx, cols[i]
				if rh == picPosterRow && i == 0 {
					if im := posters[string(cell.Img)]; im != nil {
						c.image(cx, y+(rh-picPosterH)/2, picPosterW, picPosterH, im)
					} else {
						c.rounded(cx, y+(rh-picPosterH)/2, picPosterW, picPosterH, 2, 2, picTrack)
					}
					tx, room = cx+picPosterW+12, room-picPosterW-12
				}
				s := c.fit(regular, size, cell.Text, room)
				tw := c.text(tx, base, regular, size, picInk, s)
				if cell.Sub != "" && room-tw > 50 {
					c.text(tx+tw+8, base, regular, 12, picMuted, c.fit(regular, 12, cell.Sub, room-tw-8))
				}
			}
			cx += cols[i] + gap
		}
		y += rh
		c.rect(x, y, w, 1, picTile)
	}
	if b.more {
		c.text(x, y+18, regular, 12.5, picMuted, "and more")
		y += 20
	}
	return y
}
