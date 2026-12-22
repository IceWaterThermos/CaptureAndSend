// geniconset은 macOS 앱 아이콘(.icns)을 만들 때 쓰는 iconset 폴더의 PNG를 쓴다. build/macos/build.sh가 실행한다.
//
//	go run ./internal/appicon/geniconset -out <폴더>/CaptureAgent.iconset
//
// iconutil 이름 규칙(icon_16x16.png ... icon_512x512@2x.png)의 PNG 10개를 쓰며, 폴더가 없으면 만든다.
// 이 폴더를 iconutil -c icns로 변환하면 .icns가 된다. OS와 관계없이 실행된다.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"image/png"
	"log"
	"os"
	"path/filepath"

	"github.com/IceWaterThermos/CaptureAndSend/internal/appicon"
)

// iconset은 iconutil이 요구하는 파일 이름과 픽셀 크기다. @2x 파일은 이름에 적힌 크기의 두 배 픽셀이다.
var iconset = []struct {
	name string
	size int
}{
	{"icon_16x16.png", 16},
	{"icon_16x16@2x.png", 32},
	{"icon_32x32.png", 32},
	{"icon_32x32@2x.png", 64},
	{"icon_128x128.png", 128},
	{"icon_128x128@2x.png", 256},
	{"icon_256x256.png", 256},
	{"icon_256x256@2x.png", 512},
	{"icon_512x512.png", 512},
	{"icon_512x512@2x.png", 1024},
}

func main() {
	out := flag.String("out", "", "folder to write the iconset PNG files into (required)")
	flag.Parse()
	if *out == "" {
		fmt.Fprintln(os.Stderr, "geniconset: -out is required")
		flag.Usage()
		os.Exit(2)
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatalf("geniconset: %v", err)
	}

	for _, e := range iconset {
		var buf bytes.Buffer
		if err := png.Encode(&buf, appicon.Render(e.size)); err != nil {
			log.Fatalf("geniconset: %s: %v", e.name, err)
		}
		path := filepath.Join(*out, e.name)
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			log.Fatalf("geniconset: %v", err)
		}
		log.Printf("geniconset: wrote %s (%d bytes)", path, buf.Len())
	}
}
