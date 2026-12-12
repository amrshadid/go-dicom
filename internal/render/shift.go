package render

import "math"

// Shifted is the mask v moved by shift, rows then columns (C.7.6.10.1.2):
// the value at row y, column x is the mask's at row y - shift[0], column
// x + shift[1], between pixels linearly and at the edge the edge's.
func Shifted(v []float64, columns, rows int, shift [2]float64) []float64 {
	out := make([]float64, len(v))
	at := func(x, y int) float64 {
		return v[min(max(y, 0), rows-1)*columns+min(max(x, 0), columns-1)]
	}
	for y := 0; y < rows; y++ {
		sy := float64(y) - shift[0]
		y0 := int(math.Floor(sy))
		fy := sy - float64(y0)
		for x := 0; x < columns; x++ {
			sx := float64(x) + shift[1]
			x0 := int(math.Floor(sx))
			fx := sx - float64(x0)
			top := at(x0, y0)*(1-fx) + at(x0+1, y0)*fx
			bottom := at(x0, y0+1)*(1-fx) + at(x0+1, y0+1)*fx
			out[y*columns+x] = top*(1-fy) + bottom*fy
		}
	}
	return out
}
