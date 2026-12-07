package main

import "testing"

func TestExtractUpdatedTitle(t *testing.T) {
	cases := []struct {
		name       string
		answer     string
		wantAnswer string
		wantTitle  string
	}{
		{
			name:       "no directive",
			answer:     "Yes, those blunt forked ridges confirm it is a chanterelle.",
			wantAnswer: "Yes, those blunt forked ridges confirm it is a chanterelle.",
			wantTitle:  "",
		},
		{
			name:       "plain UPDATED_TITLE directive stripped from answer",
			answer:     "You're right — looking closer at the false gills, this is the Golden Chanterelle.\n\nUPDATED_TITLE: Golden Chanterelle (Cantharellus cibarius)",
			wantAnswer: "You're right — looking closer at the false gills, this is the Golden Chanterelle.",
			wantTitle:  "Golden Chanterelle (Cantharellus cibarius)",
		},
		{
			name:       "markdown wrapped directive",
			answer:     "Good catch! Revising back to the original ID.\n**UPDATED_TITLE:** **Eastern Bluebird (Sialia sialis)**",
			wantAnswer: "Good catch! Revising back to the original ID.",
			wantTitle:  "Eastern Bluebird (Sialia sialis)",
		},
		{
			name:       "NONE ignored",
			answer:     "No change needed.\nUPDATED_TITLE: NONE",
			wantAnswer: "No change needed.",
			wantTitle:  "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotAns, gotTitle := extractUpdatedTitle(tc.answer)
			if gotAns != tc.wantAnswer {
				t.Errorf("answer:\n  got:  %q\n  want: %q", gotAns, tc.wantAnswer)
			}
			if gotTitle != tc.wantTitle {
				t.Errorf("title:\n  got:  %q\n  want: %q", gotTitle, tc.wantTitle)
			}
		})
	}
}
