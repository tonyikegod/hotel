// Package update verifies release bundles for a single HMS platform.
// The signed message covers architecture, monotonic build number and binary.
package update

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
)

// Filled by the release build. Development builds cannot install updates.
var PublicKey, Build string

const MaxSize = 64 << 20
const Path = "/edge/v1/releases/"

// Setup is the Windows setup file. It is signed like the programs, under its
// own name, so one can never pass for the other.
const Setup = "GHMS-Setup.exe"

var ErrInvalid = errors.New("invalid software release")
var ErrUnavailable = errors.New("update service unavailable")

func Current() uint64 { v, _ := strconv.ParseUint(Build, 10, 64); return v }
func Key() ed25519.PublicKey {
	b, _ := base64.StdEncoding.DecodeString(PublicKey)
	if len(b) != ed25519.PublicKeySize {
		return nil
	}
	return b
}
func Target() string {
	if runtime.GOOS == "windows" && runtime.GOARCH == "amd64" {
		return "hms.exe"
	}
	return "hms-" + runtime.GOOS + "-" + runtime.GOARCH
}
func Supported(target string) bool {
	return target == "hms-linux-amd64" || target == "hms-linux-arm64" || target == "hms.exe"
}

// HeaderSize is where the file begins inside a signed bundle. The build
// number is the last eight bytes before it.
func HeaderSize(target string) int { return len("hms/1/"+target+"/") + 8 }

func Sign(key ed25519.PrivateKey, target string, build uint64, data []byte) []byte {
	header := binary.BigEndian.AppendUint64([]byte("hms/1/"+target+"/"), build)
	message := append(header, data...)
	return append(message, ed25519.Sign(key, message)...)
}

func Verify(key ed25519.PublicKey, target string, bundle []byte) (uint64, []byte, error) {
	header := "hms/1/" + target + "/"
	if len(key) != ed25519.PublicKeySize || !(Supported(target) || target == Setup) || len(bundle) > MaxSize || len(bundle) <= len(header)+8+ed25519.SignatureSize || string(bundle[:len(header)]) != header {
		return 0, nil, ErrInvalid
	}
	end := len(bundle) - ed25519.SignatureSize
	if !ed25519.Verify(key, bundle[:end], bundle[end:]) {
		return 0, nil, ErrInvalid
	}
	id := binary.BigEndian.Uint64(bundle[len(header):])
	if id == 0 {
		return 0, nil, ErrInvalid
	}
	return id, bundle[len(header)+8 : end], nil
}

// Fetch never follows a redirect from the VPS on a PC. An empty response
// means the VPS has no newer build. Errors exclude credentials and URLs.
func Fetch(ctx context.Context, c *http.Client, location, token string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
	if err != nil {
		return nil, ErrUnavailable
	}
	client := *c
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	if res.StatusCode != http.StatusOK {
		return nil, ErrUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, MaxSize+1))
	if err != nil || len(data) > MaxSize || len(data) == 0 {
		return nil, ErrInvalid
	}
	return data, nil
}

// Disk is what Write asks of the file system. Tests put a failing step in.
type Disk struct {
	Temp    func(dir, pattern string) (*os.File, error)
	Write   func(*os.File, []byte) (int, error)
	Sync    func(*os.File) error
	Rename  func(from, to string) error
	SyncDir func(dir string) error
}

// RealDisk is the computer's own.
var RealDisk = Disk{os.CreateTemp, (*os.File).Write, (*os.File).Sync, os.Rename, syncDir}

// TempPrefix starts the name of a file that isn't whole yet. One left behind
// by a power cut can be deleted.
const TempPrefix = ".release-"

// syncDir makes the new name last through a power cut. Windows has no such
// call, and there the rename itself is enough.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// Write puts a whole file in place, or leaves what was there.
func Write(file string, data []byte, mode os.FileMode) error {
	return RealDisk.Put(file, data, mode)
}

// Put is Write on this disk.
func (k Disk) Put(file string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := k.Temp(dir, TempPrefix+"*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	n, err := k.Write(f, data)
	if err == nil && n < len(data) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = k.Sync(f)
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err := k.Rename(f.Name(), file); err != nil {
		return err
	}
	return k.SyncDir(dir)
}

// Newer asks a release source for the first bytes of a bundle, which hold
// its build number, and says whether it is newer than have. Nothing is
// trusted yet: the whole bundle is checked once it is here.
func Newer(ctx context.Context, c *http.Client, location, target string, have uint64) (bool, error) {
	head := HeaderSize(target)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
	if err != nil {
		return false, ErrUnavailable
	}
	req.Header.Set("Range", "bytes=0-"+strconv.Itoa(head-1))
	res, err := c.Do(req)
	if err != nil {
		return false, ErrUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusPartialContent {
		return false, ErrUnavailable
	}
	first := make([]byte, head)
	if _, err := io.ReadFull(res.Body, first); err != nil {
		return false, ErrUnavailable
	}
	if string(first[:head-8]) != "hms/1/"+target+"/" {
		return false, ErrInvalid
	}
	return binary.BigEndian.Uint64(first[head-8:]) > have, nil
}
