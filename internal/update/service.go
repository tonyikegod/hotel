package update

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

const (
	Child   = "HMS_EDGE_READY_FILE"
	Restart = 75
)

func Folder(data string) string { return filepath.Join(data, "updates") }

// Supervise keeps the originally installed binary in place (Windows locks a
// running executable). Only signed copies can be selected instead. A candidate
// must finish opening the DB and bind its listener before becoming active.
func Supervise(ctx context.Context, dir string) error {
	dieTogether()
	original, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	for {
		err := launch(dir, original, func(path string, started func() error) error {
			ready := filepath.Join(dir, "ready")
			if err := os.Remove(ready); err != nil && !os.IsNotExist(err) {
				return err
			}
			cmd := exec.Command(path, os.Args[1:]...)
			cmd.Env = append(os.Environ(), Child+"="+ready)
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if err := cmd.Start(); err != nil {
				return err
			}
			exit := make(chan error, 1)
			go func() { exit <- cmd.Wait() }()
			tick := time.NewTicker(250 * time.Millisecond)
			defer tick.Stop()
			timer := time.NewTimer(2 * time.Minute)
			defer timer.Stop()
			for {
				select {
				case err := <-exit:
					var failure *exec.ExitError
					if errors.As(err, &failure) && failure.ExitCode() == Restart {
						return restart
					}
					return err
				case <-tick.C:
					if _, err := os.Stat(ready); err == nil {
						tick.Stop()
						timer.Stop()
						if err := started(); err != nil {
							cmd.Process.Kill()
							<-exit
							return err
						}
					}
				case <-timer.C:
					cmd.Process.Kill()
					<-exit
					return errors.New("hotel server did not start")
				case <-ctx.Done():
					if runtime.GOOS != "windows" {
						_ = cmd.Process.Signal(os.Interrupt)
					}
					select {
					case <-exit:
					case <-time.After(30 * time.Second):
						cmd.Process.Kill()
						<-exit
					}
					return ctx.Err()
				}
			}
		})
		if ctx.Err() != nil {
			return nil
		}
		if err != restart {
			return err
		}
	}
}

var restart = errors.New("restart requested")

func launch(dir, original string, run func(string, func() error) error) error {
	path := func(name string) string { return filepath.Join(dir, name) }
	active, _ := os.ReadFile(path("active"))
	current := Current()
	if version, _, err := Verify(Key(), Target(), active); err == nil && version > current {
		current = version
	}
	for _, slot := range []string{"pending", "active", "previous"} {
		bundle, err := os.ReadFile(path(slot))
		if err != nil {
			continue
		}
		version, data, err := Verify(Key(), Target(), bundle)
		if err != nil || version <= Current() || slot == "pending" && version <= current {
			continue
		}
		execPath := path("hms-current.exe")
		if err := Write(execPath, data, 0700); err != nil {
			return err
		}
		started := false
		err = run(execPath, func() error {
			if slot == "pending" && len(active) != 0 {
				if err := Write(path("previous"), active, 0600); err != nil {
					return err
				}
			}
			if slot != "active" {
				if err := Write(path("active"), bundle, 0600); err != nil {
					return err
				}
				if slot == "pending" {
					os.Remove(path(slot))
				}
			}
			started = true
			return nil
		})
		if started || errors.Is(err, context.Canceled) || err == restart {
			return err
		}
		// Failed before binding. Preserve evidence, then try the last good build.
		_ = os.Rename(path(slot), path("failed"))
	}
	return run(original, func() error { return nil })
}
