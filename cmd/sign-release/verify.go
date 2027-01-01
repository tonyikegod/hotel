package main

import (
	"bytes"
	"crypto/ed25519"
	"debug/elf"
	"debug/pe"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"hms/internal/update"
)

// Verify the public release artifacts independently of the signing seed.
// Check the target architecture, expected build and actual binary contents.
// more adds the Windows setup file, which every real release has.
func verifyRelease(public, version, dir string, more ...string) error {
	key, err := base64.StdEncoding.DecodeString(public)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("invalid release public key")
	}
	build, err := strconv.ParseUint(version, 10, 64)
	if err != nil || build == 0 {
		return errors.New("invalid release build number")
	}
	for _, target := range append([]string{"hms-linux-amd64", "hms-linux-arm64", "hms.exe"}, more...) {
		raw, err := readRelease(filepath.Join(dir, target))
		if err != nil {
			return fmt.Errorf("%s: %w", target, err)
		}
		signed, err := readRelease(filepath.Join(dir, target+".signed"))
		if err != nil {
			return fmt.Errorf("%s.signed: %w", target, err)
		}
		if err := verifyArtifact(ed25519.PublicKey(key), target, build, raw, signed); err != nil {
			return fmt.Errorf("%s: %w", target, err)
		}
	}
	return nil
}

func readRelease(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > update.MaxSize {
		return nil, errors.New("release file is empty, oversized or not regular")
	}
	b, err := io.ReadAll(io.LimitReader(f, update.MaxSize+1))
	if err != nil {
		return nil, err
	}
	if len(b) == 0 || len(b) > update.MaxSize {
		return nil, errors.New("release file size invalid")
	}
	return b, nil
}

func verifyArtifact(key ed25519.PublicKey, target string, expected uint64, raw, signed []byte) error {
	build, data, err := update.Verify(key, target, signed)
	if err != nil {
		return err
	}
	if expected == 0 || build != expected {
		return errors.New("signed build differs from release build")
	}
	if !bytes.Equal(raw, data) {
		return errors.New("raw binary differs from signed payload")
	}
	if !matchesTarget(target, raw) {
		return errors.New("binary format or architecture differs from release target")
	}
	return nil
}

func matchesTarget(target string, raw []byte) bool {
	switch target {
	case "hms-linux-amd64", "hms-linux-arm64":
		f, err := elf.NewFile(bytes.NewReader(raw))
		if err != nil {
			return false
		}
		defer f.Close()
		machine := elf.EM_X86_64
		if target == "hms-linux-arm64" {
			machine = elf.EM_AARCH64
		}
		return f.Class == elf.ELFCLASS64 && f.Data == elf.ELFDATA2LSB &&
			f.Machine == machine && (f.Type == elf.ET_EXEC || f.Type == elf.ET_DYN)
	case "hms.exe":
		f, err := pe.NewFile(bytes.NewReader(raw))
		if err != nil {
			return false
		}
		defer f.Close()
		_, is64 := f.OptionalHeader.(*pe.OptionalHeader64)
		return is64 && f.Machine == pe.IMAGE_FILE_MACHINE_AMD64 &&
			f.Characteristics&0x0002 != 0 && f.Characteristics&0x2000 == 0 // executable, not DLL
	case update.Setup: // made by Inno Setup, whose own part is 32-bit
		f, err := pe.NewFile(bytes.NewReader(raw))
		if err != nil {
			return false
		}
		defer f.Close()
		return (f.Machine == pe.IMAGE_FILE_MACHINE_I386 || f.Machine == pe.IMAGE_FILE_MACHINE_AMD64) && f.Characteristics&0x2000 == 0
	default:
		return false
	}
}
