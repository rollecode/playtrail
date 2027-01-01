package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"

	"playtrail/internal/artwork"
	"playtrail/internal/egress"
	"playtrail/internal/store"
)

// Photos with a maker, the artist's own covers and what was copied from Last.fm, all to choose from.
func TestMorePhotos(t *testing.T) {
	e, albumID, artistID := curateEnv(t) // Gorillaz
	next := roundTrip(func(r *http.Request) (*http.Response, error) {
		q, out := r.URL.Query(), `{}`
		switch {
		case q.Get("action") == "wbsearchentities":
			out = `{"search":[{"id":"Q1","match":{"text":"Gorillaz"}},{"id":"Q2","match":{"text":"Gorillaz"}},{"id":"Q3","match":{"text":"Gorillaz live"}}]}`
		case q.Get("action") == "wbgetentities" && q.Get("ids") == "Q1|Q2":
			out = `{"entities":{"Q1":{"claims":{"P373":[{"mainsnak":{"datavalue":{"value":"Apes"}}}]}},"Q2":{"claims":{"P434":[{}],"P18":[{"mainsnak":{"datavalue":{"value":{"x":1}}}}],"P373":[{"mainsnak":{"datavalue":{"value":"Gorillaz (band)"}}}]}}}}`
		case strings.Contains(q.Get("gsrsearch"), `deepcat:"Gorillaz (band)"`):
			out = `{"query":{"pages":{"7":{"index":2,"imageinfo":[{"thumburl":"https://thumb.wikimedia.org/b/330px-B.jpg"}]},"8":{"index":1,"imageinfo":[{"thumburl":"https://thumb.wikimedia.org/a/330px-A.jpg","responsiveUrls":{"2":"https://thumb.wikimedia.org/wikipedia/commons/thumb/9/91/A_b.jpg/960px-A_b.jpg?utm_source=x"}}]}}}}`
		case q.Get("titles") == "File:A_b.jpg":
			out = `{"query":{"pages":{"8":{"imageinfo":[{"descriptionurl":"https://commons.wikimedia.org/wiki/File:A_b.jpg","extmetadata":{"Artist":{"value":"<a href=\"//x\">Jo &amp; Co</a>"},"LicenseShortName":{"value":"CC BY-SA 4.0"}}}]}}}}`
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(out)), Request: r}, nil
	})
	plain := func(c color.Color) []byte {
		img, out := image.NewRGBA(image.Rect(0, 0, 64, 64)), bytes.Buffer{}
		for i := range 64 * 64 {
			img.Set(i%64, i/64, c)
		}
		png.Encode(&out, img)
		return out.Bytes()
	}
	e.srv.Art.Gate = e.srv
	e.srv.Art.Sources = artwork.Sources(map[string]bool{"wikimedia": true}, artwork.DefaultEndpoints(), &http.Client{Transport: egress.Transport{Next: next}})
	e.srv.Art.ImageTransport = coverFixture(plain(color.White))
	cover, err := e.srv.Art.FromBytes(plain(color.Black))
	if err == nil {
		err = e.st.SetImage("album", albumID, cover)
	}
	if err != nil {
		t.Fatal(err)
	}
	hdr := map[string]string{"X-Playtrail": "1", "Content-Type": "application/json"}
	path := "/api/v1/image/artist/" + id64(artistID)
	list := func(method, body string) (sources string, ids []string) {
		t.Helper()
		var out struct{ Items []artwork.Offer }
		rr := e.do(method, path+"/suggestions", strings.NewReader(body), hdr)
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil || rr.Code != 200 {
			t.Fatalf("%d %s", rr.Code, rr.Body)
		}
		for _, o := range out.Items {
			sources += o.Source + " "
			ids = append(ids, o.ID)
		}
		return sources, ids
	}
	use := func(id string) *store.Artist {
		t.Helper()
		if rr := e.do("POST", path, strings.NewReader(`{"suggestion":"`+id+`"}`), hdr); rr.Code != 200 {
			t.Fatalf("choosing: %d %s", rr.Code, rr.Body)
		}
		a, err := e.st.GetArtist(artistID)
		if err != nil || a.Image == "" || e.st.PictureDecision("artist", artistID) != store.PictureChosen {
			t.Fatalf("after choosing: %+v %v", a, err)
		}
		return a
	}
	got, ids := list("GET", "")
	if got != "wikimedia cover " {
		t.Fatalf("to choose from: %s", got)
	}
	if a := use(ids[0]); a.Credit == nil || *a.Credit != (store.Credit{By: "Jo & Co", Licence: "CC BY-SA 4.0", URL: "https://commons.wikimedia.org/wiki/File:A_b.jpg"}) {
		t.Fatalf("credit: %+v", a.Credit)
	}
	if a := use(ids[1]); a.Credit != nil || e.st.Image("album", albumID) != cover {
		t.Fatalf("after picking the cover: %+v", a)
	}
	if got, ids = list("POST", `{"lastfm":["`+strings.Repeat("a", 32)+`","../x"]}`); got != "lastfm " {
		t.Fatalf("pasted: %s", got)
	}
	use(ids[0])
	setOut(t, e, "wikimedia", false)
	if got, _ = list("GET", ""); got != "cover " {
		t.Fatalf("Wikimedia is off, but there is %s", got)
	}
}
