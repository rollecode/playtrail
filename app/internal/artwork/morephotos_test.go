package artwork

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"playtrail/internal/egress"
	"playtrail/internal/store"
)

func TestAudioDB(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"artists":[{"strArtist":"Harbours","strArtistThumb":"https://img.example/no.jpg"},{"strArtist":"Harbour","strArtistThumb":"https://img.example/t.jpg","strArtistFanart":null,"strArtistFanart2":"https://img.example/f2.jpg"}]}`)
	}))
	defer srv.Close()
	a, ctx := &audiodb{base: srv.URL, hc: srv.Client()}, egress.With(t.Context(), egress.Open{})
	got, err := a.Suggest(ctx, "artist", store.Missing{Name: "Harbour"})
	if err != nil || len(got) != 2 || got[0].full != "https://img.example/t.jpg" || got[1].small != "https://img.example/f2.jpg/small" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestLastFMPhoto(t *testing.T) {
	id := strings.Repeat("a", 32)
	for in, want := range map[string]string{
		"https://www.last.fm/music/Harbour/+images/" + id:         fmPictures + "770x0/" + id,
		"https://www.last.fm/nl/music/Harbour/One/+images/" + id:  fmPictures + "770x0/" + id,
		"https://elsewhere.example/music/Harbour/+images/" + id:   "https://elsewhere.example/music/Harbour/+images/" + id,
		"https://www.last.fm/music/Harbour/+images/" + id + "bbb": "https://www.last.fm/music/Harbour/+images/" + id + "bbb",
	} {
		if got := LastFMPhoto(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}
