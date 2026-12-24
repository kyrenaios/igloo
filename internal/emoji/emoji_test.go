package emoji

import "testing"

func TestSearch(t *testing.T) {
	if len(All) < 1800 {
		t.Fatalf("only %d emoji", len(All))
	}
	for q, want := range map[string]string{
		"laugh": "😂", "party": "🎉", "thumbs up": "👍", "FIRE": "🔥", "red heart": "❤", "cry": "😢", "pizza": "🍕", "hund": "💯", "rofl": "🤣", "clap": "👏",
	} {
		found := false
		for i, e := range Search(q) {
			found = found || (e.Text == want && i < 12)
		}
		if !found {
			t.Errorf("%q doesn't find %s near the top", q, want)
		}
	}
	if len(Search("")) != 0 || len(Search("zzzz")) != 0 {
		t.Error("found something for nothing")
	}
}
