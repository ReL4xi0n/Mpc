// Command logogen writes the logo files (SVG, extension PNGs, exe ICO) into the repository
// whose root is the only argument. Run it through `go generate ./internal/logo`.
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"mpc/internal/logo"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: logogen <repository root>")
	}
	files := map[string][]byte{
		"assets/logo.svg":          []byte(logo.SVG()),
		"assets/logo-512.png":      logo.PNG(512, logo.Blue, logo.Mint),
		"extension/icons/logo.svg": []byte(logo.SVG()),
		"agent/winres/icon.ico":    logo.ICO(logo.Blue, logo.Mint, 16, 20, 24, 32, 40, 48, 64, 128, 256),
	}
	for _, size := range []int{16, 32, 48, 128} {
		files[fmt.Sprintf("extension/icons/%d.png", size)] = logo.PNG(size, logo.Blue, logo.Mint)
	}
	for name, data := range files {
		p := filepath.Join(os.Args[1], filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			log.Fatal(err)
		}
	}
}
