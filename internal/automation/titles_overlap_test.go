package automation

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTitlesOverlap(t *testing.T) {
	tests := []struct {
		name string
		a    string
		b    string
		want bool
	}{
		// Positive matches (same release)
		{
			name: "exact match",
			a:    "Hellboy in Hell – Nothing But Blood #1 (2026)",
			b:    "Hellboy in Hell – Nothing But Blood #1 (2026)",
			want: true,
		},
		{
			name: "punctuation and trailing extension differences",
			a:    "Hellboy in Hell – Nothing But Blood #1 (2026)",
			b:    "Hellboy.in.Hell.-.Nothing.But.Blood.#1.(2026).cbz",
			want: true,
		},
		{
			name: "C411 swapped words same volume",
			a:    "Gaston.T23.Des.Boum.et.des.Paf.Delaf.Trondheim.2026.FR.[CBZ]-DOOM",
			b:    "Gaston.T23.Delaf.Trondheim.Des.Boum.et.des.Paf.2026.FR.[CBZ]-DOOM.cbz",
			want: true,
		},
		{
			name: "hash number vs zero-padded standalone number",
			a:    "Hellboy in Hell – Nothing But Blood #1 (2026)",
			b:    "Hellboy in Hell - Nothing But Blood 001 (2026) (digital).cbz",
			want: true,
		},
		{
			name: "same pack range with different punctuation",
			a:    "Largo Winch - T01-T05 [FR] [CBZ]",
			b:    "Largo.Winch.T01-T05.FR.cbz",
			want: true,
		},
		{
			name: "pack with range vs unnumbered integrale folder",
			a:    "Nevada.Duval.Pecau.T01-T04.INTEGRALE.FR.[CBZ]",
			b:    "Nevada.Duval.Pecau.INTEGRALE.FR.[CBZ]",
			want: true,
		},
		{
			name: "numbered omnibus vs unnumbered omnibus",
			a:    "Nevada Integrale T01 FR CBZ",
			b:    "Nevada Integrale FR CBZ",
			want: true,
		},
		{
			name: "numbered special vs unnumbered special",
			a:    "Hellboy in Hell – Nothing But Blood HS1 (2026)",
			b:    "Hellboy in Hell – Nothing But Blood Hors-Serie (2026)",
			want: true,
		},
		{
			name: "series name with zero-padded digits vs explicit issue marker",
			a:    "James Bond 007 #1 (2026)",
			b:    "James Bond 007 001 (2026)",
			want: true,
		},

		// Negative matches (distinct releases that previously false-matched)
		{
			name: "sibling single issues with long series title",
			a:    "Hellboy in Hell – Nothing But Blood #1 (2026)",
			b:    "Hellboy in Hell – Nothing But Blood #2 (2026)",
			want: false,
		},
		{
			name: "issue #1 vs #10 (substring prefix trap)",
			a:    "Hellboy in Hell #1",
			b:    "Hellboy in Hell #10",
			want: false,
		},
		{
			name: "unpadded issue 1 vs 10 (substring prefix trap)",
			a:    "Saga 1",
			b:    "Saga 10",
			want: false,
		},
		{
			name: "different pack ranges same series",
			a:    "Batman #1-10 (2011)",
			b:    "Batman #1-5 (2011)",
			want: false,
		},
		{
			name: "disjoint pack ranges long series title",
			a:    "Hellboy in Hell – Nothing But Blood #1-3 (2026)",
			b:    "Hellboy in Hell – Nothing But Blood #4-6 (2026)",
			want: false,
		},
		{
			name: "pack vs single issue",
			a:    "Hellboy in Hell – Nothing But Blood #1-2 (2026)",
			b:    "Hellboy in Hell – Nothing But Blood #1 (2026)",
			want: false,
		},
		{
			name: "regular issue vs special HS1",
			a:    "Hellboy in Hell – Nothing But Blood #1 (2026)",
			b:    "Hellboy in Hell – Nothing But Blood HS1 (2026)",
			want: false,
		},
		{
			name: "regular issue vs collected TPB",
			a:    "Hellboy in Hell – Nothing But Blood #1 (2026)",
			b:    "Hellboy in Hell – Nothing But Blood Vol. 1 (TPB) (2026)",
			want: false,
		},
		{
			name: "two different specials",
			a:    "Hellboy in Hell – Nothing But Blood HS1 (2026)",
			b:    "Hellboy in Hell – Nothing But Blood HS2 (2026)",
			want: false,
		},
		{
			name: "unnumbered special vs unnumbered main release",
			a:    "Hellboy in Hell – Nothing But Blood (2026)",
			b:    "Hellboy in Hell – Nothing But Blood Hors-Série (2026)",
			want: false,
		},
		{
			name: "two differently numbered omnibuses",
			a:    "Nevada Integrale T01 FR CBZ",
			b:    "Nevada Integrale T02 FR CBZ",
			want: false,
		},
		{
			name: "series name with zero-padded digits explicit #1 vs inferred 002",
			a:    "James Bond 007 #1 (2026)",
			b:    "James Bond 007 002 (2026)",
			want: false,
		},
		{
			name: "series name with zero-padded digits inferred 001 vs 002",
			a:    "James Bond 007 001 (2026)",
			b:    "James Bond 007 002 (2026)",
			want: false,
		},
		{
			name: "pack range vs decimal issue normalizing to identical tokens",
			a:    "Saga #1-5 (2026)",
			b:    "Saga #1.5 (2026)",
			want: false,
		},
		{
			name: "inferred decimal issues sharing integer prefix",
			a:    "Saga 001.5 (2026)",
			b:    "Saga 001.6 (2026)",
			want: false,
		},
		{
			name: "inferred single issue vs collected TPB with same number",
			a:    "Saga 001 (2026)",
			b:    "Saga 001 (2026) (TPB)",
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, titlesOverlap(tc.a, tc.b))
			assert.Equal(t, tc.want, titlesOverlap(tc.b, tc.a), "titlesOverlap should be symmetric")
		})
	}
}

func TestMatchDownloadHistoryFromEntriesPrefersExactMatch(t *testing.T) {
	history := []downloadHistoryEntry{
		// Newer reboot series with high token overlap
		{seriesID: "ser-bat-16", issueID: "", title: "Batman #1-10 (2016)", status: "grabbed"},
		// Older exact match for 2011 run
		{seriesID: "ser-bat-11", issueID: "", title: "Batman #1-10 (2011)", status: "grabbed"},
	}

	sid, iid := matchDownloadHistoryFromEntries(history, "Batman #1-10 (2011)")
	assert.Equal(t, "ser-bat-11", sid)
	assert.Equal(t, "", iid)
}

func TestMatchDownloadHistoryFromEntriesDoesNotMatchDecimalForPack(t *testing.T) {
	history := []downloadHistoryEntry{
		// Newer fuzzy-matching pack row
		{seriesID: "ser-pack", issueID: "", title: "Saga #1-5 (2026) [CBZ]", status: "grabbed"},
		// Older decimal issue that normalizes to the same "saga 1 5 2026" tokens as "Saga #1-5 (2026)"
		{seriesID: "ser-dec", issueID: "iss-1-5", title: "Saga #1.5 (2026)", status: "grabbed"},
	}

	sid, iid := matchDownloadHistoryFromEntries(history, "Saga #1-5 (2026)")
	assert.Equal(t, "ser-pack", sid)
	assert.Equal(t, "", iid)
}

func TestQueueItemCoversIssueStatusExcludedExactHistory(t *testing.T) {
	noIssues := func(string) []issueCandidateRow { return nil }

	// Case 1: An older 'imported' row for the SAME issue with the exact queue title must NOT
	// hide the issue's newer fuzzy-matching 'grabbed' row during the active-queue ("grabbed") pass.
	issSame := downloadingIssueRow{id: "iss-1", seriesID: "ser-1", number: "1", normNum: "1"}
	pqSame := preparedQueueItem{
		item: EnrichedQueueItem{Title: "The Lost Chapter (2026)"},
	}
	historySame := []reconcileHistoryRow{
		{id: "h-new", seriesID: "ser-1", issueID: "iss-1", releaseTitle: "The Lost Chapter (2026) [CBZ]", status: "grabbed"},
		{id: "h-old", seriesID: "ser-1", issueID: "iss-1", releaseTitle: "The Lost Chapter (2026)", status: "imported"},
	}
	assert.True(t, queueItemCoversIssue(pqSame, issSame, historySame, "grabbed", noIssues))

	// Case 2: An 'imported' row for a DIFFERENT sibling issue with the exact queue title must
	// still prevent a fuzzy-overlapping 'grabbed' row of this issue from claiming that download.
	issSib := downloadingIssueRow{id: "cap-a", seriesID: "ser-cap", number: "A", normNum: "a"}
	pqSib := preparedQueueItem{
		item: EnrichedQueueItem{Title: "The Long Adventures of Captain Morgan - L'Étoile du Soir (2025)"},
	}
	historySib := []reconcileHistoryRow{
		{id: "h-a", seriesID: "ser-cap", issueID: "cap-a", releaseTitle: "The Long Adventures of Captain Morgan - L'Étoile du Matin (2025)", status: "grabbed"},
		{id: "h-b", seriesID: "ser-cap", issueID: "cap-b", releaseTitle: "The Long Adventures of Captain Morgan - L'Étoile du Soir (2025)", status: "imported"},
	}
	assert.False(t, queueItemCoversIssue(pqSib, issSib, historySib, "grabbed", noIssues))
}
