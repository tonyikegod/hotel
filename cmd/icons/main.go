// Run go run ./cmd/icons from the project root.
package main

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
)

func main() {
	for _, n := range []int{192, 512} {
		for _, prefix := range []string{"", "mask-"} {
			im := image.NewRGBA(image.Rect(0, 0, n, n))
			for y := 0; y < n; y++ {
				for x := 0; x < n; x++ {
					u, v := x*100/n, y*100/n
					c := color.RGBA{9, 62, 53, 255}
					if v >= 24 && v < 76 && (u >= 24 && u < 36 || u >= 64 && u < 76 || v >= 44 && v < 56 && u >= 32 && u < 68) {
						c = color.RGBA{217, 247, 154, 255}
					}
					im.Set(x, y, c)
				}
			}
			f, e := os.Create(fmt.Sprintf("internal/cloud/platform_web/%s%d.png", prefix, n))
			if e != nil {
				panic(e)
			}
			if e = png.Encode(f, im); e != nil {
				panic(e)
			}
			f.Close()
		}
	}
}
