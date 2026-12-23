package tui

import "math"

// Courbes de niveau en caractères, comme sur le site : elles occupent la
// place libre sous la liste des projets.

const reliefRamp = ".:-~+=xo"

func drawRelief(c *canvas, x0, y0, x1, y1, tick int) {
	drift := float64(tick)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			fx, fy := float64(x), float64(y)
			height := noise(fx*0.045+drift*0.02+3, fy*0.16+7) + 0.35*noise(fx*0.11+20, fy*0.3+drift*0.015)
			line := 1 - 2*math.Abs(frac(height*6)-0.5)
			if line <= 0.35 {
				continue
			}
			s := relief1
			if line > 0.72 {
				s = relief2
			}
			c.put(x, y, string(reliefRamp[min(len(reliefRamp)-1, int((line-0.35)*12))]), s)
		}
	}
}

func frac(v float64) float64 { return v - math.Floor(v) }

// noise est un bruit lissé entre 0 et 1.
func noise(x, y float64) float64 {
	i, j := math.Floor(x), math.Floor(y)
	u, v := smooth(x-i), smooth(y-j)
	top := hash(i, j)*(1-u) + hash(i+1, j)*u
	bottom := hash(i, j+1)*(1-u) + hash(i+1, j+1)*u
	return top*(1-v) + bottom*v
}

func smooth(t float64) float64 { return t * t * (3 - 2*t) }

func hash(x, y float64) float64 {
	a, b := frac(x*123.34), frac(y*456.21)
	d := a*(a+45.32) + b*(b+45.32)
	return frac((a + d) * (b + d))
}
