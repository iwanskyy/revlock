package daemon

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"revlock/internal/engine"
)

// signIn is one GitHub sign-in on its way. GitHub's own program does it and keeps the login; Revlock never sees a password.
type signIn struct {
	mu   sync.Mutex
	stop context.CancelFunc
}

const deviceURL = "https://github.com/login/device"

var deviceCode = regexp.MustCompile(`\b[A-Z0-9]{4}-[A-Z0-9]{4}\b`)

// start asks GitHub for a code that the person types on github.com. The program then waits until that is done.
func (s *signIn) start(ctx context.Context) (string, error) {
	gh := engine.Tool("gh")
	if gh == "" {
		return "", errors.New("GitHub's program gh is not installed on this computer. Install it from cli.github.com, then try again. A public project works without it: paste its link above.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stop != nil {
		s.stop() // an older code is of no use once there is a new one
	}
	ctx, stop := context.WithTimeout(ctx, 15*time.Minute)
	s.stop = stop
	cmd := exec.CommandContext(ctx, gh, "auth", "login", "--hostname", "github.com", "--git-protocol", "https", "--web", "--skip-ssh-key")
	cmd.Env = append(os.Environ(), "GH_BROWSER=true", "GH_PROMPT_DISABLED=1", "NO_COLOR=1") // the page opens in the browser the person is using
	out, w, err := os.Pipe()
	if err != nil {
		stop()
		return "", err
	}
	cmd.Stdout, cmd.Stderr = w, w
	err = cmd.Start()
	w.Close()
	if err != nil {
		out.Close()
		stop()
		return "", err
	}
	code, said := make(chan string, 1), make(chan string, 1)
	go func() {
		defer stop()
		defer out.Close()
		var last string
		for sc := bufio.NewScanner(out); sc.Scan(); {
			if c := deviceCode.FindString(sc.Text()); c != "" {
				select {
				case code <- c:
				default:
				}
			} else if t := strings.TrimSpace(sc.Text()); t != "" {
				last = t
			}
		}
		cmd.Wait()
		said <- last
	}()
	select {
	case c := <-code:
		return c, nil
	case t := <-said:
		if t == "" {
			t = "it ended without a word"
		}
		return "", errors.New("GitHub sign-in did not start: " + t)
	case <-time.After(20 * time.Second):
		stop()
		return "", errors.New("GitHub does not answer. Check the internet connection and try again.")
	}
}
