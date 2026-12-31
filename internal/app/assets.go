// assets.go 应用图标（程序化生成）与图片请求路由（/picture/<名> 磁盘读取）。
package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"bugzia-notes/internal/store"
)

// appIconBytes 程序化生成应用图标：玫红圆角方块 + 三条白色横线（便签意象）。
func appIconBytes() []byte {
	const s = 32
	const radius = 6
	rose := color.NRGBA{R: 201, G: 88, B: 119, A: 255}
	line := color.NRGBA{R: 255, G: 255, B: 255, A: 235}
	img := image.NewNRGBA(image.Rect(0, 0, s, s))
	r := float64(radius)
	inIcon := func(x, y int) bool {
		fx, fy := float64(x)+0.5, float64(y)+0.5
		cx, cy := cornerClamp(fx, s, r), cornerClamp(fy, s, r)
		dx, dy := fx-cx, fy-cy
		return dx*dx+dy*dy <= r*r
	}
	for y := 0; y < s; y++ {
		for x := 0; x < s; x++ {
			if inIcon(x, y) {
				img.Set(x, y, rose)
			}
		}
	}
	for _, y := range []int{11, 16, 21} {
		for x := 7; x < 25; x++ {
			if inIcon(x, y) {
				img.Set(x, y, line)
			}
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func cornerClamp(v float64, size int, r float64) float64 {
	lo, hi := r, float64(size)-r
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// pictureHandler 拦截 /picture/<名> 请求从磁盘读图返回（v4.2.0 方案 A）。
// 严格文件名校验防路径穿越（宽松白名单会放行「..」）；图片路径但不合法或
// 不存在直接 404，不落入内嵌资产；其余请求原样转发。
func pictureHandler(dir string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/picture/") {
			name := strings.TrimPrefix(r.URL.Path, "/picture/")
			if store.IsPictureName(name) {
				p := filepath.Join(dir, name)
				if _, err := os.Stat(p); err == nil {
					http.ServeFile(w, r, p)
					return
				}
			}
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}
