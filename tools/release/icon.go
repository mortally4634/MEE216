// This file is part of "MEE216"
//
// Copyright (C) 2026 mortally4634
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published
// by the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version, with the HWABAG License Modifier applied.
//
// The HWABAG License Modifier requires the inclusion of an additional image (HWABAG.png)
// in the top level this software's directory tree. This content is clearly
// separable from functional elements and does not restrict user freedoms.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program. If not, see <https://www.gnu.org/licenses/>.
//
// Modifier text is available in LICENSE file provided with this software

package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
)

// The program icon: a padlock, described on a 64 by 64 grid.

var (
	purple = color.NRGBA{0x49, 0x38, 0xd6, 0xff}
	white  = color.NRGBA{0xff, 0xff, 0xff, 0xff}
)

func inRoundedRect(x, y, left, top, w, h, r float64) bool {
	if x < left || x > left+w || y < top || y > top+h {
		return false
	}
	dx := max(left+r-x, 0, x-(left+w-r))
	dy := max(top+r-y, 0, y-(top+h-r))
	return dx*dx+dy*dy <= r*r
}

func distanceToSegment(x, y, x1, y1, x2, y2 float64) float64 {
	dx, dy := x2-x1, y2-y1
	t := 0.0
	if l := dx*dx + dy*dy; l > 0 {
		t = min(max(((x-x1)*dx+(y-y1)*dy)/l, 0), 1)
	}
	return math.Hypot(x-x1-t*dx, y-y1-t*dy)
}

func iconColour(x, y float64) color.NRGBA {
	for _, line := range []float64{35, 40.5, 46} {
		if distanceToSegment(x, y, 20, line, 44, line) <= 1.25 {
			return purple
		}
	}
	if inRoundedRect(x, y, 14, 28, 36, 25, 6) {
		return white
	}
	shackle := min(distanceToSegment(x, y, 21, 30, 21, 23), distanceToSegment(x, y, 43, 30, 43, 23))
	if y <= 23 {
		shackle = min(shackle, math.Abs(math.Hypot(x-32, y-23)-11))
	}
	if shackle <= 3 {
		return white
	}
	if inRoundedRect(x, y, 0, 0, 64, 64, 15) {
		return purple
	}
	return color.NRGBA{}
}

// drawIcon renders the icon at n by n pixels, smoothing edges by averaging
// several samples per pixel.
func drawIcon(n int) image.Image {
	const samples = 4
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	scale := 64 / float64(n*samples)
	for py := range n {
		for px := range n {
			var r, g, b, a int
			for sy := range samples {
				for sx := range samples {
					c := iconColour((float64(px*samples+sx)+0.5)*scale, (float64(py*samples+sy)+0.5)*scale)
					if c.A != 0 {
						r, g, b, a = r+int(c.R), g+int(c.G), b+int(c.B), a+1
					}
				}
			}
			if a > 0 {
				img.SetNRGBA(px, py, color.NRGBA{uint8(r / a), uint8(g / a), uint8(b / a),
					uint8(a * 255 / (samples * samples))})
			}
		}
	}
	return img
}

func iconPNG(n int) ([]byte, error) {
	var b bytes.Buffer
	err := png.Encode(&b, drawIcon(n))
	return b.Bytes(), err
}

// icns builds a macOS icon file, which is a list of tagged PNG images.
func icns() ([]byte, error) {
	var body []byte
	for _, e := range []struct {
		tag  string
		size int
	}{{"icp4", 16}, {"icp5", 32}, {"ic07", 128}, {"ic08", 256}, {"ic09", 512}} {
		p, err := iconPNG(e.size)
		if err != nil {
			return nil, err
		}
		body = append(body, e.tag...)
		body = binary.BigEndian.AppendUint32(body, uint32(len(p)+8))
		body = append(body, p...)
	}
	out := binary.BigEndian.AppendUint32([]byte("icns"), uint32(len(body)+8))
	return append(out, body...), nil
}
