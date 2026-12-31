package scan

import (
	"bufio"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestMeasure writes what the scanner finds in a folder, so that it can be compared with other scanners on a set that
// people have labelled, such as CredData. REVLOCK_MEASURE is the folder and REVLOCK_MEASURE_OUT the file to write.
func TestMeasure(t *testing.T) {
	dir, to := os.Getenv("REVLOCK_MEASURE"), os.Getenv("REVLOCK_MEASURE_OUT")
	if dir == "" || to == "" {
		t.Skip("only when asked")
	}
	raw := os.Getenv("REVLOCK_MEASURE_RAW") != "" // the numbers the judge learns from, one line per place
	var files []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			files = append(files, p)
		}
		return nil
	})
	f, err := os.Create(to)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	defer w.Flush()
	Secrets("x.go", []byte("warm"))
	start, next := time.Now(), make(chan string)
	var mu sync.Mutex
	var wg sync.WaitGroup
	n, size := 0, int64(0)
	for range 3 * runtime.NumCPU() { // most of them wait for the disk
		wg.Go(func() {
			for p := range next {
				in, err := os.Open(p)
				if err != nil {
					continue
				}
				var b []byte
				if st, serr := in.Stat(); serr == nil && st.Size() <= MaxFile { // the program does not read larger ones either
					b = make([]byte, st.Size())
					_, err = io.ReadFull(in, b)
				}
				in.Close()
				if err != nil {
					continue
				}
				rel, _ := filepath.Rel(filepath.Dir(dir), p)
				rel = filepath.ToSlash(rel)
				if raw {
					var l []string
					if len(b) <= MaxFile && !Skip(rel) && !strings.Contains(string(b[:min(len(b), 8000)]), "\x00") {
						text := string(b)
						ls := linesOf(text)
						hits := places(rel, text, ls)
						a := describe(rel, text, ls, hits)
						for _, h := range hits {
							if plain(text, &h) {
								continue
							}
							rule := ""
							if h.rule != nil {
								rule = h.rule.ID
							}
							j, _ := json.Marshal([]any{rel, h.line + 1, h.last + 1, h.from - ls.l[h.line], h.to - ls.l[h.line], rule, a.features(text, ls, &h), words(text, rel, ls, &h)})
							l = append(l, string(j))
						}
					}
					mu.Lock()
					size += int64(len(b))
					n += len(l)
					if len(l) > 0 {
						w.WriteString(strings.Join(l, "\n") + "\n")
					}
					mu.Unlock()
					continue
				}
				l := Secrets(rel, b)
				mu.Lock()
				size += int64(len(b))
				for _, x := range l {
					n++
					x.Shown, x.ID = "", ""
					j, _ := json.Marshal(x)
					w.Write(append(j, '\n'))
				}
				mu.Unlock()
			}
		})
	}
	for _, p := range files {
		next <- p
	}
	close(next)
	wg.Wait()
	t.Logf("%d files, %d MB, %d findings, %.1f s", len(files), size>>20, n, time.Since(start).Seconds())
}
