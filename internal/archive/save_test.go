package archive

import (
	"testing"

	"golang.org/x/text/encoding/charmap"
)

func TestOriginalBytes(t *testing.T) {
	// Given UTF-8 text that Chrome decoded as windows-1252 (no charset declared)
	original := []byte("Eén werkplek — €5")
	mojibake, err := charmap.Windows1252.NewDecoder().Bytes(original)
	if err != nil {
		t.Fatal(err)
	}

	// When recovering the original bytes
	got, err := originalBytes(mojibake, "")

	// Then the server's UTF-8 bytes come back
	if err != nil || string(got) != string(original) {
		t.Fatalf("got %q, %v; want %q", got, err, original)
	}

	// Given UTF-8 text that Chrome decoded as Latin-1, where 0x80-0x9F become C1 controls
	latin1, _ := charmap.ISO8859_1.NewDecoder().Bytes(original)

	// When recovering, then the server's UTF-8 bytes come back as well
	if got, err := originalBytes(latin1, ""); err != nil || string(got) != string(original) {
		t.Fatalf("latin-1: got %q, %v; want %q", got, err, original)
	}

	// Given text Chrome already decoded correctly, when recovering, then it is left alone
	for _, text := range []string{"Eén werkplek", "plain ascii", "日本語"} {
		if got, _ := originalBytes([]byte(text), ""); string(got) != text {
			t.Errorf("changed correctly decoded %q into %q", text, got)
		}
	}

	// Given Latin-1 text with a declared charset, when recovering, then it is encoded back
	if got, _ := originalBytes([]byte("café"), "iso-8859-1"); string(got) != "caf\xe9" {
		t.Errorf("got %q, want latin-1 bytes", got)
	}
}

func TestIsVariant(t *testing.T) {
	// Given a file path with spaces and keys with RSC and POST variant suffixes
	spaced := "cdn.example.com/hubfs/Web repositioning/image 1.webp"
	rsc := "example.com/page?_rsc=1" + RscVariant(func(string) string { return "" })
	post := "example.com/api" + PostVariant([]byte("{}"))

	// When classifying them
	got := []bool{IsVariant(spaced), IsVariant(rsc), IsVariant(post)}

	// Then only the suffixed keys are variants
	if got[0] || !got[1] || !got[2] {
		t.Fatalf("IsVariant = %v, want [false true true]", got)
	}
}
