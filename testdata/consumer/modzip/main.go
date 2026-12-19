// Command modzip converts git archive's tar stream to a module zip.
// Explicit directory entries contribute to zip hashes but not unpacked hashes.
package main

import (
	"archive/tar"
	"archive/zip"
	"errors"
	"io"
	"log"
	"os"
)

func main() {
	src := tar.NewReader(os.Stdin)
	dst := zip.NewWriter(os.Stdout)
	for {
		h, err := src.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			log.Fatal(err)
		}
		if h.Typeflag == tar.TypeDir || h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if h.Typeflag != tar.TypeReg {
			log.Fatalf("unsupported entry %s", h.Name)
		}
		w, err := dst.Create(h.Name)
		if err != nil {
			log.Fatal(err)
		}
		if _, err := io.Copy(w, src); err != nil {
			log.Fatal(err)
		}
	}
	if err := dst.Close(); err != nil {
		log.Fatal(err)
	}
}
