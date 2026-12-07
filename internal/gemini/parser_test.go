package gemini

import "testing"

// Locks in parser behavior so any future change to the marker
// shape stays compatible with the prompt the Mac and Android
// clients also use. If you add a new marker shape, add a row
// here AND update the corresponding Swift / Kotlin clients.
func TestParse(t *testing.T) {
	cases := []struct {
		name           string
		raw            string
		wantTitle      string
		wantNotes      string
		wantTranscript string
		wantNature     string
	}{
		{
			name: "standard three-line",
			raw: "TITLE: Eastern Bluebird (Sialia sialis)\n" +
				"NOTES: A small North American thrush with brilliant blue plumage.\n" +
				"TRANSCRIPT: NONE",
			wantTitle:      "Eastern Bluebird (Sialia sialis)",
			wantNotes:      "A small North American thrush with brilliant blue plumage.",
			wantTranscript: "",
		},
		{
			name: "transcript multi-line until eof",
			raw: "TITLE: Sign at Trailhead\n" +
				"NOTES: A wooden trail sign.\n" +
				"TRANSCRIPT: Welcome to Bear Mountain\nElevation 1284 ft\nNo dogs past this point",
			wantTitle:      "Sign at Trailhead",
			wantNotes:      "A wooden trail sign.",
			wantTranscript: "Welcome to Bear Mountain\nElevation 1284 ft\nNo dogs past this point",
		},
		{
			name: "markdown-wrapped markers",
			raw: "**TITLE:** Boletus edulis\n" +
				"**NOTES:** The classic porcini.\n" +
				"**TRANSCRIPT:** NONE",
			wantTitle:      "Boletus edulis",
			wantNotes:      "The classic porcini.",
			wantTranscript: "",
		},
		{
			name: "synonym markers (Common Name / Description)",
			raw: "Common Name: Red Maple\n" +
				"Description: A common deciduous tree native to eastern North America.",
			wantTitle:      "Red Maple",
			wantNotes:      "A common deciduous tree native to eastern North America.",
			wantTranscript: "",
		},
		{
			name:           "no markers — whole body becomes notes",
			raw:            "I think this might be a kind of fern but I'm not confident.",
			wantTitle:      "",
			wantNotes:      "I think this might be a kind of fern but I'm not confident.",
			wantTranscript: "",
		},
		{
			name: "transcript NONE collapses to empty",
			raw: "TITLE: Mushroom\n" +
				"NOTES: A small brown mushroom.\n" +
				"TRANSCRIPT: NONE",
			wantTitle:      "Mushroom",
			wantNotes:      "A small brown mushroom.",
			wantTranscript: "",
		},
		{
			name: "multi-line recipe notes before transcript",
			raw: "TITLE: Brown Butter Sage Gnocchi (Bon Appétit)\n" +
				"NOTES: Pillowy potato gnocchi tossed in nutty brown butter and crispy sage leaves.\n" +
				"Prep Time: 20 mins\n" +
				"Cook Time: 10 mins\n" +
				"Servings: 4 servings\n\n" +
				"Ingredients:\n" +
				"- 1 lb potato gnocchi\n" +
				"- 4 tbsp unsalted butter\n" +
				"- 12 fresh sage leaves\n\n" +
				"Instructions:\n" +
				"1. Boil gnocchi in salted water until they float.\n" +
				"2. Melt butter with sage leaves until browned, then toss with gnocchi.\n" +
				"TRANSCRIPT: Brown Butter Sage Gnocchi\nServes 4\n1 lb potato gnocchi...",
			wantTitle: "Brown Butter Sage Gnocchi (Bon Appétit)",
			wantNotes: "Pillowy potato gnocchi tossed in nutty brown butter and crispy sage leaves.\n" +
				"Prep Time: 20 mins\n" +
				"Cook Time: 10 mins\n" +
				"Servings: 4 servings\n\n" +
				"Ingredients:\n" +
				"- 1 lb potato gnocchi\n" +
				"- 4 tbsp unsalted butter\n" +
				"- 12 fresh sage leaves\n\n" +
				"Instructions:\n" +
				"1. Boil gnocchi in salted water until they float.\n" +
				"2. Melt butter with sage leaves until browned, then toss with gnocchi.",
			wantTranscript: "Brown Butter Sage Gnocchi\nServes 4\n1 lb potato gnocchi...",
		},
		{
			// Known Swift parser behavior we're matching: extractValue
			// trims trailing `*_` characters from the value, which loses
			// the closing marker of an italic scientific name. Leading
			// marker survives because trimming strips equally from both
			// ends and the title starts with a non-marker character. If
			// we ever want to fix this, fix it in stash-mac first and
			// land the same change here.
			name: "trailing italic marker is lost (Swift parity)",
			raw: "TITLE: Boletus *edulis*\n" +
				"NOTES: details",
			wantTitle: "Boletus *edulis",
			wantNotes: "details",
		},
		{
			name: "nature JSON section parsed cleanly without leaking into transcript",
			raw: "TITLE: Golden Chanterelle (Cantharellus cibarius)\n" +
				"NOTES: Choice edible mushroom with false gills. Often confused with Jack-o'-lantern.\n" +
				"TRANSCRIPT: NONE\n" +
				`NATURE: {"category":"mushroom","scientific_name":"Cantharellus cibarius","biogeography":{"regions":["US-OR","US-NY"]},"seasonality":{"north_months":[0,0,0,0,0,1,3,3,3,2,1,0]},"morphology":{"lookalikes":[{"name":"Jack-o'-lantern (Omphalotus illudens)","toxicity":"toxic","distinguisher":"True sharp gills"}]}}`,
			wantTitle:      "Golden Chanterelle (Cantharellus cibarius)",
			wantNotes:      "Choice edible mushroom with false gills. Often confused with Jack-o'-lantern.",
			wantTranscript: "",
			wantNature:     `{"category":"mushroom","scientific_name":"Cantharellus cibarius","biogeography":{"regions":["US-OR","US-NY"]},"seasonality":{"north_months":[0,0,0,0,0,1,3,3,3,2,1,0]},"morphology":{"lookalikes":[{"name":"Jack-o'-lantern (Omphalotus illudens)","toxicity":"toxic","distinguisher":"True sharp gills"}]}}`,
		},
		{
			name: "nature NONE collapses to empty",
			raw: "TITLE: Trail Sign\n" +
				"NOTES: Wooden sign.\n" +
				"TRANSCRIPT: Bear Mountain\n" +
				"NATURE: NONE",
			wantTitle:      "Trail Sign",
			wantNotes:      "Wooden sign.",
			wantTranscript: "Bear Mountain",
			wantNature:     "",
		},
		{
			name: "nature fenced multi-line JSON is stripped and compacted",
			raw: "TITLE: Red Maple (Acer rubrum)\n" +
				"NOTES: Common deciduous tree.\n" +
				"TRANSCRIPT: NONE\n" +
				"NATURE:\n```json\n{\n  \"category\": \"tree\",\n  \"scientific_name\": \"Acer rubrum\"\n}\n```",
			wantTitle:      "Red Maple (Acer rubrum)",
			wantNotes:      "Common deciduous tree.",
			wantTranscript: "",
			wantNature:     `{"category":"tree","scientific_name":"Acer rubrum"}`,
		},
		{
			name: "malformed nature JSON is ignored without breaking title or notes",
			raw: "TITLE: Unknown Mushroom\n" +
				"NOTES: Small brown cap.\n" +
				"TRANSCRIPT: NONE\n" +
				"NATURE: {broken json",
			wantTitle:      "Unknown Mushroom",
			wantNotes:      "Small brown cap.",
			wantTranscript: "",
			wantNature:     "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Parse(tc.raw)
			if got.Title != tc.wantTitle {
				t.Errorf("Title:\n  got:  %q\n  want: %q", got.Title, tc.wantTitle)
			}
			if got.Notes != tc.wantNotes {
				t.Errorf("Notes:\n  got:  %q\n  want: %q", got.Notes, tc.wantNotes)
			}
			if got.Transcript != tc.wantTranscript {
				t.Errorf("Transcript:\n  got:  %q\n  want: %q", got.Transcript, tc.wantTranscript)
			}
			if string(got.Nature) != tc.wantNature {
				t.Errorf("Nature:\n  got:  %q\n  want: %q", string(got.Nature), tc.wantNature)
			}
		})
	}
}

func TestIsTransient(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"empty response", ErrEmptyResponse, false},
		{"missing key", ErrMissingKey, false},
		{"503 unavailable", &HTTPError{Status: 503, Body: "model overloaded"}, true},
		{"429 plain rate limit", &HTTPError{Status: 429, Body: "rate limit exceeded"}, true},
		{"429 free-tier quota", &HTTPError{Status: 429, Body: "quota exceeded: free_tier_requests"}, false},
		{"429 billing quota", &HTTPError{Status: 429, Body: "quota exceeded; please add billing"}, false},
		{"429 budget-exceeded", &HTTPError{Status: 429, Body: "budget-exceeded"}, false},
		{"401 unauthorized", &HTTPError{Status: 401, Body: "invalid key"}, false},
		{"403 forbidden", &HTTPError{Status: 403, Body: "permission denied"}, false},
		{"500 server error", &HTTPError{Status: 500, Body: "internal"}, true},
		{"400 bad request", &HTTPError{Status: 400, Body: "bad request"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsTransient(tc.err); got != tc.want {
				t.Errorf("IsTransient(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestIsKeyRejected(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"401", &HTTPError{Status: 401, Body: "..."}, true},
		{"403", &HTTPError{Status: 403, Body: "..."}, true},
		{"400 API_KEY_INVALID", &HTTPError{Status: 400, Body: `{"error":{"status":"INVALID_ARGUMENT","message":"API_KEY_INVALID"}}`}, true},
		{"400 unrelated", &HTTPError{Status: 400, Body: "bad json"}, false},
		{"429 quota", &HTTPError{Status: 429, Body: "quota"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsKeyRejected(tc.err); got != tc.want {
				t.Errorf("IsKeyRejected(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
