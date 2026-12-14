package device

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"strconv"

	"github.com/naru-jpn/rein/agent"
)

// annotateImage draws boxes and a grid in the image coordinate system.
// viewRect maps the full image to protocol coordinates.
func annotateImage(src image.Image, viewRect agent.Rect, elems []Element, grid bool, gridStep int) *image.RGBA {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)

	imgW, imgH := dst.Bounds().Dx(), dst.Bounds().Dy()
	if imgW == 0 || imgH == 0 {
		return dst
	}
	if viewRect.Empty() {
		viewRect = agent.Rect{Width: float64(imgW), Height: float64(imgH)}
	}
	sx := float64(imgW) / viewRect.Width
	sy := float64(imgH) / viewRect.Height
	toX := func(x float64) int { return int(math.Round((x - viewRect.X) * sx)) }
	toY := func(y float64) int { return int(math.Round((y - viewRect.Y) * sy)) }

	// Keep labels readable at logical and native resolutions.
	glyphScale := 1
	if imgW > 1100 {
		glyphScale = 3
	} else if imgW > 600 {
		glyphScale = 2
	}

	if grid {
		step := gridStep
		if step <= 0 {
			step = DefaultGridStep
		}
		drawCoordGrid(dst, viewRect, step, toX, toY, glyphScale)
	}
	if len(elems) > 0 {
		drawElementBoxes(dst, viewRect, elems, toX, toY, glyphScale)
	}
	return dst
}

func drawCoordGrid(dst *image.RGBA, viewRect agent.Rect, step int, toX, toY func(float64) int, glyphScale int) {
	w, h := dst.Bounds().Dx(), dst.Bounds().Dy()
	lineColor := color.RGBA{R: 0, G: 200, B: 220, A: 140}
	labelBG := color.RGBA{R: 16, G: 24, B: 32, A: 200}
	labelFG := color.RGBA{R: 255, G: 255, B: 255, A: 255}

	startX := int(math.Ceil(viewRect.X/float64(step))) * step
	endX := int(math.Floor((viewRect.X+viewRect.Width)/float64(step))) * step
	for gx := startX; gx <= endX; gx += step {
		px := toX(float64(gx))
		if px < 0 || px >= w {
			continue
		}
		blendVLine(dst, px, 0, h-1, lineColor)
		if gx > startX || px > 4 {
			drawLabel(dst, px+2, 2, strconv.Itoa(gx), glyphScale, labelBG, labelFG)
		}
	}

	startY := int(math.Ceil(viewRect.Y/float64(step))) * step
	endY := int(math.Floor((viewRect.Y+viewRect.Height)/float64(step))) * step
	for gy := startY; gy <= endY; gy += step {
		py := toY(float64(gy))
		if py < 0 || py >= h {
			continue
		}
		blendHLine(dst, 0, w-1, py, lineColor)
		if gy > startY || py > 4 {
			drawLabel(dst, 2, py+2, strconv.Itoa(gy), glyphScale, labelBG, labelFG)
		}
	}
}

func drawElementBoxes(dst *image.RGBA, viewRect agent.Rect, elems []Element, toX, toY func(float64) int, glyphScale int) {
	w, h := dst.Bounds().Dx(), dst.Bounds().Dy()
	thickness := max(2, glyphScale)
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}

	for i, el := range elems {
		if el.Frame.Empty() || el.Frame.Intersect(viewRect).Empty() {
			continue
		}
		x0 := clampInt(toX(el.Frame.X), 0, w-1)
		y0 := clampInt(toY(el.Frame.Y), 0, h-1)
		x1 := clampInt(toX(el.Frame.X+el.Frame.Width)-1, 0, w-1)
		y1 := clampInt(toY(el.Frame.Y+el.Frame.Height)-1, 0, h-1)
		if x1 <= x0 || y1 <= y0 {
			continue
		}
		col := roleColor(el.Role)
		drawRectBorder(dst, x0, y0, x1, y1, thickness, col)
		drawLabel(dst, x0, y0, strconv.Itoa(i), glyphScale, col, white)
	}
}

func roleColor(role Role) color.RGBA {
	switch role {
	case RoleTap:
		return color.RGBA{R: 229, G: 57, B: 53, A: 235}
	case RoleInput:
		return color.RGBA{R: 30, G: 136, B: 229, A: 235}
	case RoleToggle:
		return color.RGBA{R: 67, G: 160, B: 71, A: 235}
	case RoleScroll:
		return color.RGBA{R: 142, G: 36, B: 170, A: 235}
	default:
		return color.RGBA{R: 245, G: 124, B: 0, A: 210}
	}
}

func drawRectBorder(dst *image.RGBA, x0, y0, x1, y1, thickness int, c color.RGBA) {
	for t := 0; t < thickness; t++ {
		if y0+t <= y1 {
			blendHLine(dst, x0, x1, y0+t, c)
		}
		if y1-t >= y0 {
			blendHLine(dst, x0, x1, y1-t, c)
		}
		if x0+t <= x1 {
			blendVLine(dst, x0+t, y0, y1, c)
		}
		if x1-t >= x0 {
			blendVLine(dst, x1-t, y0, y1, c)
		}
	}
}

func blendHLine(dst *image.RGBA, x0, x1, y int, c color.RGBA) {
	b := dst.Bounds()
	if y < b.Min.Y || y >= b.Max.Y {
		return
	}
	x0 = max(x0, b.Min.X)
	x1 = min(x1, b.Max.X-1)
	for x := x0; x <= x1; x++ {
		blendPixel(dst, x, y, c)
	}
}

func blendVLine(dst *image.RGBA, x, y0, y1 int, c color.RGBA) {
	b := dst.Bounds()
	if x < b.Min.X || x >= b.Max.X {
		return
	}
	y0 = max(y0, b.Min.Y)
	y1 = min(y1, b.Max.Y-1)
	for y := y0; y <= y1; y++ {
		blendPixel(dst, x, y, c)
	}
}

func blendPixel(dst *image.RGBA, x, y int, src color.RGBA) {
	if !image.Pt(x, y).In(dst.Bounds()) {
		return
	}
	i := dst.PixOffset(x, y)
	if src.A == 255 {
		dst.Pix[i] = src.R
		dst.Pix[i+1] = src.G
		dst.Pix[i+2] = src.B
		dst.Pix[i+3] = 255
		return
	}
	a := uint32(src.A)
	inv := 255 - a
	dst.Pix[i] = uint8((uint32(src.R)*a + uint32(dst.Pix[i])*inv) / 255)
	dst.Pix[i+1] = uint8((uint32(src.G)*a + uint32(dst.Pix[i+1])*inv) / 255)
	dst.Pix[i+2] = uint8((uint32(src.B)*a + uint32(dst.Pix[i+2])*inv) / 255)
	dst.Pix[i+3] = 255
}

func drawLabel(dst *image.RGBA, x, y int, text string, scale int, bg, fg color.RGBA) {
	if text == "" {
		return
	}
	const glyphW, glyphH = 5, 7
	pad := scale
	charAdvance := (glyphW + 1) * scale
	boxW := len(text)*charAdvance - scale + pad*2
	boxH := glyphH*scale + pad*2

	// Move labels inside the screen at the edges.
	b := dst.Bounds()
	if x+boxW > b.Max.X {
		x = max(b.Min.X, b.Max.X-boxW)
	}
	if y+boxH > b.Max.Y {
		y = max(b.Min.Y, b.Max.Y-boxH)
	}
	for py := y; py < y+boxH; py++ {
		blendHLine(dst, x, x+boxW-1, py, bg)
	}

	cx := x + pad
	cy := y + pad
	for _, r := range text {
		g, ok := bitmapGlyphs[r]
		if ok {
			for row := 0; row < glyphH; row++ {
				bits := g[row]
				for col := 0; col < glyphW; col++ {
					if bits&(1<<(glyphW-1-col)) != 0 {
						for dy := 0; dy < scale; dy++ {
							for dx := 0; dx < scale; dx++ {
								blendPixel(dst, cx+col*scale+dx, cy+row*scale+dy, fg)
							}
						}
					}
				}
			}
		}
		cx += charAdvance
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Bitmap digits keep annotations independent of system fonts.
var bitmapGlyphs = map[rune][7]uint8{
	'0': {0b01110, 0b10001, 0b10011, 0b10101, 0b11001, 0b10001, 0b01110},
	'1': {0b00100, 0b01100, 0b00100, 0b00100, 0b00100, 0b00100, 0b01110},
	'2': {0b01110, 0b10001, 0b00001, 0b00110, 0b01000, 0b10000, 0b11111},
	'3': {0b11110, 0b00001, 0b00001, 0b01110, 0b00001, 0b00001, 0b11110},
	'4': {0b00010, 0b00110, 0b01010, 0b10010, 0b11111, 0b00010, 0b00010},
	'5': {0b11111, 0b10000, 0b11110, 0b00001, 0b00001, 0b10001, 0b01110},
	'6': {0b00110, 0b01000, 0b10000, 0b11110, 0b10001, 0b10001, 0b01110},
	'7': {0b11111, 0b00001, 0b00010, 0b00100, 0b01000, 0b01000, 0b01000},
	'8': {0b01110, 0b10001, 0b10001, 0b01110, 0b10001, 0b10001, 0b01110},
	'9': {0b01110, 0b10001, 0b10001, 0b01111, 0b00001, 0b00010, 0b01100},
	'-': {0b00000, 0b00000, 0b00000, 0b11111, 0b00000, 0b00000, 0b00000},
}
