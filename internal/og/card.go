package og

import (
	"bytes"
	"cmp"
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/png"
	"io"
	"sync"
)

const (
	CardWidth       = 1200
	CardHeight      = 630
	TemplateDefault = "default"
	TemplatePoster  = "poster"
	TemplateIcon    = "icon"
	DefaultTemplate = TemplateDefault
	renderVersion   = "v2"
)

type Icon struct {
	Key  string // Blob hash. Opening the blob is deferred until a cache miss.
	Open func() (io.ReadCloser, error)
}

type Card struct {
	Template    string
	Title       string
	Description string
	SiteName    string
	DisplayURL  string
	Badge       string
	Accent      string
	Seed        string
	Icon        Icon
}

func (c Card) Digest() string {
	h := sha256.New()
	for _, field := range []string{
		renderVersion, cmp.Or(c.Template, DefaultTemplate), c.Title, c.Description,
		c.SiteName, c.DisplayURL, c.Badge, c.Accent, c.Seed, c.Icon.Key,
	} {
		fmt.Fprintf(h, "%d:%s", len(field), field)
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

type templateFunc func(*Renderer, Card) image.Image

var templates = map[string]templateFunc{
	TemplateDefault: (*Renderer).drawDefault,
	TemplatePoster:  (*Renderer).drawPoster,
	TemplateIcon:    (*Renderer).drawIcon,
}

func Templates() []string {
	return []string{TemplateDefault, TemplatePoster, TemplateIcon}
}

func ValidTemplate(name string) bool {
	return templates[name] != nil
}

type entry struct {
	key string
	png []byte
}

type Renderer struct {
	mu    sync.Mutex // Also serializes use of mutable font faces on cache misses.
	limit int
	cache map[string]*list.Element
	lru   list.List
	fonts faces
}

func NewRenderer(cacheSize int) (*Renderer, error) {
	if cacheSize <= 0 {
		cacheSize = 64
	}
	r := &Renderer{limit: cacheSize, cache: make(map[string]*list.Element)}
	if err := r.fonts.load(); err != nil {
		return nil, err
	}
	return r, nil
}

// RenderPNG returns shared immutable PNG data.
func (r *Renderer) RenderPNG(card Card) ([]byte, error) {
	key := card.Digest()
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.cache[key]; e != nil {
		r.lru.MoveToFront(e)
		return e.Value.(entry).png, nil
	}
	render := templates[card.Template]
	if render == nil {
		render = templates[DefaultTemplate]
	}
	var b bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&b, render(r, card)); err != nil {
		return nil, err
	}
	r.cache[key] = r.lru.PushFront(entry{key, b.Bytes()})
	if len(r.cache) > r.limit {
		old := r.lru.Remove(r.lru.Back()).(entry)
		delete(r.cache, old.key)
	}
	return b.Bytes(), nil
}
