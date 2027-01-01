package store

import "strings"

// Credit is who made a picture, under which licence, and the page about it.
type Credit struct {
	By      string `json:"by"`
	Licence string `json:"licence"`
	URL     string `json:"url"`
}

// SetCredit remembers who made a picture; an empty credit is for pictures that need none.
func (s *Store) SetCredit(image string, c Credit) error {
	if c == (Credit{}) {
		return nil
	}
	_, err := s.DB.Exec(`INSERT OR REPLACE INTO image_credits(image,by,licence,url) VALUES(?,?,?,?)`, image, c.By, c.Licence, c.URL)
	return err
}

func (s *Store) credit(image string) *Credit {
	var c Credit
	if s.DB.QueryRow(`SELECT by,licence,url FROM image_credits WHERE image=?`, image).Scan(&c.By, &c.Licence, &c.URL) != nil {
		return nil
	}
	if !strings.HasPrefix(c.URL, "https://") { // a restored back-up can hold anything
		c.URL = ""
	}
	return &c
}

// Cover is the cover of an album.
type Cover struct{ Image, Title string }

// ArtistCovers lists the covers of an artist's own albums, the most played first.
func (s *Store) ArtistCovers(id int64) (out []Cover, err error) {
	rows, err := s.DB.Query(`SELECT b.image,b.title FROM album_artists x JOIN albums b ON b.id=x.album_id LEFT JOIN tracks t ON t.album_id=b.id
		LEFT JOIN track_stats l ON l.track_id=t.id WHERE x.artist_id=? AND coalesce(b.image,'')!='' GROUP BY b.image ORDER BY sum(l.plays) DESC,b.id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c Cover
		if err := rows.Scan(&c.Image, &c.Title); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// RetryArtistsOf forgets that no photo was found for the artists of an album: they can use its cover now.
func (s *Store) RetryArtistsOf(album int64) {
	_, _ = s.DB.Exec(`DELETE FROM image_tries WHERE kind='artist' AND item_id IN (SELECT artist_id FROM album_artists WHERE album_id=?)`, album)
}
