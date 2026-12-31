package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
)

// Live is what the running product sent: errors, times, log lines and recordings of visits.
type Live struct {
	On     bool            `json:"on"`
	Server bool            `json:"server"`        // there is a server where it could be switched on
	DSN    string          `json:"dsn,omitempty"` // this address goes into the product and may be public
	Errors *CrashReport    `json:"errors,omitempty"`
	Speed  json.RawMessage `json:"speed,omitempty"`
	Visits json.RawMessage `json:"visits,omitempty"`
	Old    bool            `json:"old,omitempty"` // the service does not know times and logs yet
	Error  string          `json:"error,omitempty"`
}

func (e *Engine) Live(ctx context.Context, r *Repo, hours int) (*Live, error) {
	x := &Live{}
	if r.Cfg == nil || r.Cfg.Ingest.Endpoint == "" {
		return x, nil
	}
	x.On, x.DSN = true, e.Creds(r.Cfg.Ingest.Endpoint).DSN
	type got struct {
		what string
		b    json.RawMessage
		err  error
	}
	c := make(chan got, 2)
	for _, w := range []string{"speed?hours=" + strconv.Itoa(max(1, min(720, hours))), "visits"} {
		go func() {
			var b json.RawMessage
			err := e.API(ctx, r, "GET", "/live/"+w, nil, &b)
			c <- got{w, b, err}
		}()
	}
	rep, err := e.Crashes(ctx, r)
	if err != nil {
		x.Error = err.Error()
	} else {
		x.Errors = rep
	}
	for range 2 {
		switch g := <-c; {
		case g.err != nil:
			x.Old = true
		case g.what == "visits":
			x.Visits = g.b
		default:
			x.Speed = g.b
		}
	}
	return x, nil
}

var visitRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// LiveMore asks for one thing: the slowest visit of a page, log lines, or a recording.
func (e *Engine) LiveMore(ctx context.Context, r *Repo, what string, q url.Values) (json.RawMessage, error) {
	p := "/live/"
	switch what {
	case "slow":
		p += "speed?" + url.Values{"name": {q.Get("name")}}.Encode()
	case "logs":
		v := url.Values{"q": {q.Get("q")}}
		for _, k := range []string{"level", "before"} {
			if n, err := strconv.ParseInt(q.Get(k), 10, 64); err == nil && n > 0 {
				v.Set(k, strconv.FormatInt(n, 10))
			}
		}
		p += "logs?" + v.Encode()
	case "visit":
		if !visitRe.MatchString(q.Get("id")) {
			return nil, errors.New("there is no such recording")
		}
		p += "visits/" + q.Get("id")
	default:
		return nil, errors.New("unknown question")
	}
	var b json.RawMessage
	return b, e.API(ctx, r, "GET", p, nil, &b)
}

func (e *Engine) ForgetVisit(ctx context.Context, r *Repo, id string) error {
	if !visitRe.MatchString(id) {
		return errors.New("there is no such recording")
	}
	return e.API(ctx, r, "DELETE", "/live/visits/"+id, nil, nil)
}
