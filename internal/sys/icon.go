package sys

import "math"

// RenderShineIcon generates a crisp RGBA square icon featuring Shine's 4-point sparkle
// inside a rounded sky-blue/indigo gradient badge (no external asset files required).
func RenderShineIcon(size int) []byte {
	buf := make([]byte, size*size*4)
	fsize := float64(size)
	half := fsize / 2.0
	rad := fsize * 0.24

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			fx := float64(x) + 0.5
			fy := float64(y) + 0.5

			// Signed distance to rounded square badge.
			bx := math.Abs(fx-half) - (half - rad - fsize*0.04)
			by := math.Abs(fy-half) - (half - rad - fsize*0.04)
			outside := math.Hypot(math.Max(bx, 0), math.Max(by, 0)) + math.Min(math.Max(bx, by), 0) - rad
			alpha := clamp01(0.5 - outside)
			if alpha <= 0 {
				continue
			}

			// Diagonal gradient: cyan-sky (#0EA5E9) -> indigo (#4F46E5)
			t := clamp01((fx + fy) / (2.0 * fsize))
			r := lerp(14, 79, t)
			g := lerp(165, 70, t)
			b := lerp(233, 229, t)

			// 4-point star (astroid-like diamond) at center.
			nx := math.Abs(fx-half) / (fsize * 0.34)
			ny := math.Abs(fy-half) / (fsize * 0.34)
			starDist := math.Pow(nx, 0.58) + math.Pow(ny, 0.58)
			starMask := clamp01((1.0 - starDist) * 5.0)
			if starMask > 0 {
				r = lerp(r, 255, starMask)
				g = lerp(g, 255, starMask)
				b = lerp(b, 255, starMask)
			}

			idx := (y*size + x) * 4
			buf[idx+0] = byte(r)
			buf[idx+1] = byte(g)
			buf[idx+2] = byte(b)
			buf[idx+3] = byte(alpha * 255)
		}
	}
	return buf
}

func lerp(a, b, t float64) float64 { return a + (b-a)*t }

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
