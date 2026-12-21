package durable_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/duncanite/go-matter/internal/durable"
)

// changing names the file a child of the test changes without pause.
const changing = "DURABLE_TEST_CHANGING"

// heavy makes a change take long enough to be killed in.
const heavy = 256 << 10

// TestMain is the test binary, or the child a test of it starts: one that
// changes a file until it is killed, and says each change it was told is
// done.
func TestMain(m *testing.M) {
	path := os.Getenv(changing)
	if path == "" {
		m.Run()

		return
	}

	file, err := durable.Open[kept](path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	for {
		var done int

		err = file.Update(context.Background(), func(value *kept) error {
			value.Count++
			value.Bytes = make([]byte, heavy)
			done = value.Count

			return nil
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}

		fmt.Fprintln(os.Stdout, done)
	}
}

func TestAProcessKilledInAChangeLeavesTheFileWhole(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "kept.json")
	last := 0

	for round := range 20 {
		child := exec.CommandContext(t.Context(), os.Args[0])

		child.Env = append(os.Environ(), changing+"="+path)
		child.Stderr = os.Stderr

		said, err := child.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}

		if err = child.Start(); err != nil {
			t.Fatal(err)
		}

		lines := bufio.NewScanner(said)
		if !lines.Scan() {
			t.Fatalf("round %d: the child changed nothing", round)
		}

		// While it lives the file is its own.
		if _, err = durable.Open[kept](path); !errors.Is(err, durable.ErrHeld) {
			t.Fatalf("round %d: opened beside the child: %v", round, err)
		}

		told := make(chan int, 1)

		go func() {
			heard, _ := strconv.Atoi(strings.TrimSpace(lines.Text()))
			for lines.Scan() {
				heard, _ = strconv.Atoi(strings.TrimSpace(lines.Text()))
			}

			told <- heard
		}()

		time.Sleep(time.Duration(1+round*2) * time.Millisecond)

		if err = child.Process.Kill(); err != nil {
			t.Fatal(err)
		}

		// Wait closes the pipe: what the child said is read to its end first.
		heard := <-told
		_ = child.Wait()

		// A change it was told is done is in the file; the one it was
		// killed in is there whole or not at all.
		file, err := durable.Open[kept](path)
		if err != nil {
			t.Fatalf("round %d: after the kill: %v", round, err)
		}

		seen := count(t, file)
		if seen < heard || seen > heard+1 || seen <= last {
			t.Fatalf("round %d: the child said %d after %d, the file holds %d", round, heard, last, seen)
		}

		last = seen

		if err = file.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
