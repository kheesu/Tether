package sshx

import (
	"bufio"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Hosts are the host aliases of the ssh config (c.ConfigFile, else
// ~/.ssh/config) and the files it includes, in the order given. Patterns
// ("*", "?", "!") and Match blocks name no single host and are left out.
func (c *Client) Hosts() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	file := c.ConfigFile
	if file == "" {
		file = filepath.Join(home, ".ssh", "config")
	}
	var hosts []string
	seen := map[string]bool{}
	err = readHosts(file, filepath.Join(home, ".ssh"), home, 0, func(h string) {
		if !seen[h] {
			seen[h] = true
			hosts = append(hosts, h)
		}
	})
	return hosts, err
}

// readHosts reads the Host lines of file, following Include, whose relative
// paths are in sshDir. A missing file has none.
func readHosts(file, sshDir, home string, depth int, add func(string)) error {
	if depth > 16 {
		return errors.New("ssh config includes nest too deep")
	}
	f, err := os.Open(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	for sc := bufio.NewScanner(f); sc.Scan(); {
		key, rest, _ := strings.Cut(strings.TrimSpace(sc.Text()), " ")
		if k, v, ok := strings.Cut(key, "="); ok {
			key, rest = k, v+" "+rest
		}
		args := strings.Fields(strings.ReplaceAll(rest, "=", " "))
		switch strings.ToLower(key) {
		case "host":
			for _, h := range args {
				h = strings.Trim(h, `"`)
				if h != "" && !strings.ContainsAny(h, "*?!") {
					add(h)
				}
			}
		case "include":
			for _, pattern := range args {
				pattern = strings.Trim(pattern, `"`)
				if rest, ok := strings.CutPrefix(pattern, "~/"); ok {
					pattern = filepath.Join(home, rest)
				} else if !filepath.IsAbs(pattern) {
					pattern = filepath.Join(sshDir, pattern)
				}
				matches, _ := filepath.Glob(pattern)
				slices.Sort(matches)
				for _, m := range matches {
					if err := readHosts(m, sshDir, home, depth+1, add); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}
