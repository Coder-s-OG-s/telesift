package grafana

import (
	"context"
	"encoding/json"
	"net/url"
	"sync"
)

// libraryCache fetches each Grafana library panel at most once per scan,
// however many dashboards use it.
type libraryCache struct {
	s     *Scanner
	root  string
	token string

	mu      sync.Mutex
	entries map[string]*libraryEntry
}

type libraryEntry struct {
	once  sync.Once
	model *panel // nil when the fetch or the parse failed
}

func newLibraryCache(s *Scanner, root, token string) *libraryCache {
	return &libraryCache{s: s, root: root, token: token, entries: map[string]*libraryEntry{}}
}

// get returns the library panel's model, or nil if it can't be fetched.
func (c *libraryCache) get(ctx context.Context, uid string) *panel {
	c.mu.Lock()
	e, ok := c.entries[uid]
	if !ok {
		e = &libraryEntry{}
		c.entries[uid] = e
	}
	c.mu.Unlock()

	e.once.Do(func() {
		body, err := c.s.get(ctx, c.root+"/api/library-elements/"+url.PathEscape(uid), c.token)
		if err != nil {
			return
		}
		var resp struct {
			Result struct {
				Model json.RawMessage `json:"model"`
			} `json:"result"`
		}
		if err := json.Unmarshal(body, &resp); err != nil || len(resp.Result.Model) == 0 {
			return
		}
		var p panel
		if err := json.Unmarshal(resp.Result.Model, &p); err != nil {
			return
		}
		e.model = &p
	})
	return e.model
}

// resolveLibraryPanels fills in each library panel that has no queries of
// its own with the queries of its library model. A panel that can't be
// resolved keeps its library reference, so panelRefs still counts it as
// using every metric.
func resolveLibraryPanels(ctx context.Context, c *libraryCache, panels []panel) {
	if c == nil {
		return
	}
	for i := range panels {
		p := &panels[i]
		if p.Library != nil && p.Library.UID != "" && len(p.Targets) == 0 {
			if model := c.get(ctx, p.Library.UID); model != nil {
				p.Targets = model.Targets
				if !p.Datasource.set {
					p.Datasource = model.Datasource
				}
				p.Library = nil
			}
		}
		resolveLibraryPanels(ctx, c, p.Panels)
	}
}
