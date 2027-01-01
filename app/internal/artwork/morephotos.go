package artwork

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"playtrail/internal/egress"
	"playtrail/internal/store"
)

// More places with photos of artists.

// audiodb is TheAudioDB. 123 is the key it publishes for free use, with 30 requests a minute.
type audiodb struct {
	base string
	hc   *http.Client
	lane lane
}

var audiodbGap = 2 * time.Second

func (a *audiodb) ID() string { return "audiodb" }

func (a *audiodb) Find(ctx context.Context, kind string, m store.Missing) (string, error) {
	found, err := a.Suggest(ctx, kind, m)
	if err != nil || len(found) == 0 {
		return "", err
	}
	return found[0].full, nil
}

func (a *audiodb) Suggest(ctx context.Context, kind string, m store.Missing) (out []candidate, err error) {
	if kind != "artist" {
		return nil, nil
	}
	var r struct {
		Artists []map[string]any `json:"artists"`
	}
	if err := a.lane.get(ctx, a.hc, audiodbGap, a.base+"/search.php?s="+url.QueryEscape(m.Name), &r); err != nil {
		return nil, err
	}
	for _, x := range r.Artists {
		name, _ := x["strArtist"].(string)
		if !same(m.Name, name) {
			continue
		}
		for _, k := range []string{"Thumb", "Fanart", "Fanart2", "Fanart3", "Fanart4", "WideThumb"} {
			if u, _ := x["strArtist"+k].(string); u != "" {
				out = append(out, candidate{title: name, full: u, small: u + "/small", px: 700})
			}
		}
	}
	return out, nil
}

var appleArtistRe = regexp.MustCompile(`property="og:image" content="(https://[a-z0-9-]+\.mzstatic\.com/image/thumb/AMCArtistImages[^"]+/)[^/"]+"`)

// photo finds the photo on the public page of an artist at Apple Music; for others that page shows album art.
func (i *itunes) photo(ctx context.Context, artist string) ([]candidate, error) {
	var r struct {
		Results []struct {
			Name string `json:"artistName"`
			Page string `json:"artistLinkUrl"`
		}
	}
	if err := i.lane.get(ctx, i.hc, itunesGap, i.base+"/search?media=music&entity=musicArtist&limit=5&term="+url.QueryEscape(artist), &r); err != nil {
		return nil, err
	}
	for _, h := range r.Results {
		if !same(artist, h.Name) || !strings.HasPrefix(h.Page, "https://music.apple.com/") {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.Page, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "Playtrail/1.0 (self-hosted scrobbler)")
		resp, err := i.hc.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("apple music: status %d", resp.StatusCode)
		}
		page, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if m := appleArtistRe.FindSubmatch(page); m != nil {
			return []candidate{{title: h.Name, full: string(m[1]) + "1000x1000bb.jpg", small: string(m[1]) + "300x300bb.jpg", px: 1000}}, nil
		}
		return nil, err
	}
	return nil, nil
}

// ownCovers offers the covers of an artist's own albums, to fill the places that are left.
func (f *Fetcher) ownCovers(artist int64) (out []candidate) {
	covers, err := f.Store.ArtistCovers(artist)
	if err != nil {
		f.Log.Warn("listing covers failed", "err", err)
	}
	for _, c := range covers[:min(len(covers), maxOffered)] {
		if len(c.Image) < 3 || filepath.Base(c.Image) != c.Image {
			continue
		}
		for _, n := range slices.Backward(Sizes) { // a small picture has no large size
			raw, err := os.ReadFile(filepath.Join(f.Dir, c.Image[:2], c.Image, fmt.Sprintf("%dx%d.jpg", n, n)))
			if err == nil {
				out = append(out, candidate{title: c.Title, raw: raw, px: n, source: "cover"})
				break
			}
		}
	}
	return out
}

// coverFor gives an artist nobody has a photo of the cover of the album you played most.
func (f *Fetcher) coverFor(ctx context.Context, m store.Missing) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	covers, err := f.Store.ArtistCovers(m.ID)
	if err != nil || len(covers) == 0 || f.stale(ctx) || ctx.Err() != nil {
		return false
	}
	set, err := f.Store.SetFoundImage("artist", m, covers[0].Image)
	return set && err == nil
}

var (
	fmIDRe    = regexp.MustCompile(`^[0-9a-f]{32}$`)
	fmPhotoRe = regexp.MustCompile(`^https?://(?:www\.)?last\.fm/(?:[a-z]{2}/)?music/[^?#]+/\+images/([0-9a-f]{32})(?:[/?#]|$)`)
)

// LastFMPhoto turns the address of a photo's page on Last.fm into that of the photo; another address stays as it is.
func LastFMPhoto(u string) string {
	if m := fmPhotoRe.FindStringSubmatch(u); m != nil {
		return fmt.Sprintf("%s%dx0/%s", fmPictures, fmLargest, m[1])
	}
	return u
}

// Pasted offers the pictures someone copied from the photo page on Last.fm, by their numbers there.
func (f *Fetcher) Pasted(ctx context.Context, kind string, id int64, pictures []string) (Suggestions, error) {
	ctx = f.pin(ctx)
	m, err := f.Store.MissingFor(kind, id)
	if err != nil {
		return Suggestions{}, err
	}
	var found []candidate
	for _, p := range pictures {
		if fmIDRe.MatchString(p) {
			found = append(found, candidate{title: m.Name, source: "lastfm", px: fmLargest,
				full: fmt.Sprintf("%s%dx0/%s", fmPictures, fmLargest, p), small: fmPictures + "300x300/" + p})
		}
	}
	return Suggestions{Offers: f.offer(ctx, kind, id, found)}, ctx.Err()
}

// credited saves the maker of a picture that may only be shown with their name.
func (f *Fetcher) credited(ctx context.Context, o Offer, save func() (string, error)) (string, error) {
	if o.Source != "wikimedia" {
		return save()
	}
	credit, err := f.Credit(egress.To(ctx, o.Source), o.full)
	if err != nil {
		return "", fmt.Errorf("download failed: %w", err)
	}
	id, err := save()
	if err != nil {
		return "", err
	}
	return id, f.Store.SetCredit(id, credit)
}
