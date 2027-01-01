package artwork

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"playtrail/internal/store"
)

// wikimedia has free photos of artists on Commons, found through Wikidata. Their makers must be named, see Credit.
type wikimedia struct {
	data, commons string
	hc            *http.Client
	lane          lane
}

var wikimediaGap = 200 * time.Millisecond

func (w *wikimedia) ID() string { return "wikimedia" }

// Find stays empty: only a photo someone picked gets a line with its maker.
func (w *wikimedia) Find(context.Context, string, store.Missing) (string, error) { return "", nil }

func (w *wikimedia) ask(ctx context.Context, base string, q url.Values, v any) error {
	q.Set("format", "json")
	return w.lane.get(ctx, w.hc, wikimediaGap, base+"?"+q.Encode(), v)
}

// category is the Commons category of a musician or band: an item with a MusicBrainz number and this very name.
func (w *wikimedia) category(ctx context.Context, artist string) (string, error) {
	var hits struct {
		Search []struct {
			ID    string
			Match struct{ Text string }
		}
	}
	if err := w.ask(ctx, w.data, url.Values{"action": {"wbsearchentities"}, "search": {artist}, "language": {"en"}, "type": {"item"}, "limit": {"10"}}, &hits); err != nil {
		return "", err
	}
	var ids []string
	for _, h := range hits.Search {
		if same(artist, h.Match.Text) {
			ids = append(ids, h.ID)
		}
	}
	if len(ids) == 0 {
		return "", nil
	}
	var items struct {
		Entities map[string]struct {
			Claims map[string][]struct {
				Mainsnak struct {
					Datavalue struct{ Value json.RawMessage }
				}
			}
		}
	}
	if err := w.ask(ctx, w.data, url.Values{"action": {"wbgetentities"}, "ids": {strings.Join(ids, "|")}, "props": {"claims"}}, &items); err != nil {
		return "", err
	}
	for _, id := range ids {
		claims := items.Entities[id].Claims
		if len(claims["P434"]) == 0 || len(claims["P373"]) == 0 { // MusicBrainz artist, Commons category
			continue
		}
		var name string
		_ = json.Unmarshal(claims["P373"][0].Mainsnak.Datavalue.Value, &name)
		return name, nil
	}
	return "", nil
}

type commonsFile struct {
	Index     int
	Imageinfo []struct {
		ThumbURL       string
		ResponsiveURLs map[string]string
		DescriptionURL string
		Extmetadata    map[string]struct{ Value any }
	}
}

func (w *wikimedia) files(ctx context.Context, q url.Values) ([]commonsFile, error) {
	var r struct {
		Query struct{ Pages map[string]commonsFile }
	}
	q.Set("action", "query")
	q.Set("prop", "imageinfo")
	if err := w.ask(ctx, w.commons, q, &r); err != nil {
		return nil, err
	}
	var out []commonsFile
	for _, f := range r.Query.Pages {
		if len(f.Imageinfo) > 0 {
			out = append(out, f)
		}
	}
	slices.SortFunc(out, func(a, b commonsFile) int { return cmp.Compare(a.Index, b.Index) })
	return out, nil
}

func (w *wikimedia) Suggest(ctx context.Context, kind string, m store.Missing) (out []candidate, err error) {
	if kind != "artist" {
		return nil, nil
	}
	cat, err := w.category(ctx, m.Name)
	if err != nil || cat == "" {
		return nil, err
	}
	found, err := w.files(ctx, url.Values{"generator": {"search"}, "gsrnamespace": {"6"}, "gsrlimit": {"12"},
		"gsrsearch": {`deepcat:"` + strings.ReplaceAll(cat, `"`, "") + `" filemime:image/jpeg`}, "iiprop": {"url"}, "iiurlwidth": {"330"}})
	for _, f := range found {
		if i := f.Imageinfo[0]; i.ResponsiveURLs["2"] != "" { // the larger size; without one the photo is tiny
			out = append(out, candidate{title: m.Name, full: i.ResponsiveURLs["2"], small: i.ThumbURL, px: 660})
		}
	}
	return out, err
}

var tagRe = regexp.MustCompile(`<[^>]*>`)

// Credit names the maker and the licence of a photo on Wikimedia Commons, and the page about it.
func (f *Fetcher) Credit(ctx context.Context, raw string) (store.Credit, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return store.Credit{}, err
	}
	name := path.Base(u.Path)
	if strings.Contains(u.Path, "/thumb/") {
		name = path.Base(path.Dir(u.Path))
	}
	for _, src := range f.Sources {
		w, ok := src.(*wikimedia)
		if !ok {
			continue
		}
		found, err := w.files(ctx, url.Values{"titles": {"File:" + name}, "iiprop": {"url|extmetadata"}, "iiextmetadatafilter": {"Artist|LicenseShortName"}})
		if err != nil {
			return store.Credit{}, err
		}
		if len(found) == 0 {
			break
		}
		say := func(k string) string {
			v, _ := found[0].Imageinfo[0].Extmetadata[k].Value.(string)
			return strings.Join(strings.Fields(html.UnescapeString(tagRe.ReplaceAllString(v, " "))), " ")
		}
		by := []rune(cmp.Or(say("Artist"), "Wikimedia Commons"))
		return store.Credit{By: string(by[:min(len(by), 120)]), Licence: say("LicenseShortName"), URL: found[0].Imageinfo[0].DescriptionURL}, nil
	}
	return store.Credit{}, errors.New("the maker of this photo is not known")
}
