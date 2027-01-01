// Command sign-release runs only in the release environment. A base64
// Ed25519 seed is supplied through the environment, never a command argument.
package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"hms/internal/update"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "-verify" {
		if err := verifyRelease(os.Getenv("HMS_RELEASE_PUBLIC"), os.Getenv("HMS_BUILD"), "dist", update.Setup); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("verified signed release bundles and matching binaries")
		return
	}
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: sign-release [-verify]")
		os.Exit(2)
	}
	if err := sign(os.Getenv("HMS_RELEASE_SEED"), os.Getenv("HMS_RELEASE_PUBLIC"), os.Getenv("HMS_BUILD"), "dist"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func sign(secret, public, version, dir string) error {
	seed, err := base64.StdEncoding.DecodeString(secret)
	if err != nil || len(seed) != ed25519.SeedSize {
		return errors.New("invalid signing seed")
	}
	key := ed25519.NewKeyFromSeed(seed)
	if base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)) != public {
		return errors.New("public key does not match")
	}
	build, err := strconv.ParseUint(version, 10, 64)
	if err != nil || build == 0 {
		return errors.New("invalid build number")
	}
	for _, target := range []string{"hms.exe", "hms-linux-amd64", "hms-linux-arm64", update.Setup} {
		file := filepath.Join(dir, target)
		b, err := os.ReadFile(file)
		if target == update.Setup && errors.Is(err, os.ErrNotExist) {
			continue // -verify says whether a release may be without it
		}
		if err != nil {
			return err
		}
		if err := os.WriteFile(file+".signed", update.Sign(key, target, build, b), 0644); err != nil {
			return err
		}
	}
	return nil
}
