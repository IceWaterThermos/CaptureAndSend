// genicon은 실행 파일 아이콘 파일을 다시 만든다. 저장소 루트에서 go generate로 실행한다.
//
//	go run ./internal/appicon/genicon
//
// assets/CaptureAgent.ico와 rsrc_windows_amd64.syso를 쓴다. go build는 .syso를 Windows x64 실행 파일에
// 리소스로 넣으므로 아이콘을 바꾼 뒤에는 이 명령을 다시 실행하고 두 파일을 함께 커밋한다.
package main

import (
	"flag"
	"log"
	"os"
	"path/filepath"

	"github.com/IceWaterThermos/CaptureAndSend/internal/appicon"
)

func main() {
	ico := flag.String("ico", filepath.Join("assets", "CaptureAgent.ico"), "path of the .ico file to write")
	syso := flag.String("syso", "rsrc_windows_amd64.syso", "path of the resource object to write")
	flag.Parse()

	icoData, err := appicon.ICO(appicon.Sizes)
	if err != nil {
		log.Fatalf("genicon: %v", err)
	}
	sysoData, err := appicon.Syso(appicon.Sizes)
	if err != nil {
		log.Fatalf("genicon: %v", err)
	}
	for path, data := range map[string][]byte{*ico: icoData, *syso: sysoData} {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			log.Fatalf("genicon: %v", err)
		}
		log.Printf("genicon: wrote %s (%d bytes)", path, len(data))
	}
}
