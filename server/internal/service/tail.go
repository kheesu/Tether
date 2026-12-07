package service

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// tailFile prints the last n lines of path to w, then polls for appended output
// while follow is true until interrupted by SIGINT or SIGTERM.
func tailFile(w io.Writer, path string, lines int, follow bool) error {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf(l10n.T("Log file not found: %s"), path)
		}
		return err
	}
	defer f.Close()

	var ring []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if lines <= 0 {
			fmt.Fprintln(w, line)
			continue
		}
		ring = append(ring, line)
		if len(ring) > lines {
			ring = ring[len(ring)-lines:]
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	for _, line := range ring {
		fmt.Fprintln(w, line)
	}
	if !follow {
		return nil
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pos, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	buf := make([]byte, 32*1024)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		n, rerr := f.Read(buf)
		if n > 0 {
			pos += int64(n)
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
		}
		if rerr != nil && !errors.Is(rerr, io.EOF) {
			return rerr
		}
		if n == 0 {
			// Detect log truncation or rotation.
			if st, serr := os.Stat(path); serr == nil && st.Size() < pos {
				if nf, oerr := os.Open(path); oerr == nil {
					f.Close()
					f = nf
					pos = 0
					continue
				}
			}
			select {
			case <-ctx.Done():
				return nil
			case <-ticker.C:
			}
		}
	}
}
