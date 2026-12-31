package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSeasonStartScheduledPlayers(t *testing.T) {
	rows, err := readScheduleCSV(os.Getenv("LIGA_TEST_SCHEDULE"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		rows = []ScheduleRow{{Season: "new", Day: 1, Player1: "A", Player2: "B"}, {Season: "old", Day: 1, Player1: "X", Player2: "Y"}}
	}
	id := rows[len(rows)-1].Season
	raw := makeLeagueOverview("Eigene Liga", id, "Saison 3", true, nil)
	ov := overviewWithScheduledPlayers(raw, rows)
	expected := 2
	if os.Getenv("LIGA_TEST_SCHEDULE") != "" {
		expected = 6
	}
	if len(ov.Players) != expected || len(raw.Players) != 0 || len(ov.Matches) != 0 {
		t.Fatalf("unexpected players: %v", ov.Players)
	}
	if len(seasonAwardsForOverview(raw)) != 0 {
		t.Fatal("awards without matches")
	}
	v := currentMatchdayView(ov, rows)
	if v.Day != 1 || v.Completed != 0 {
		t.Fatalf("matchday %v", v)
	}
	st := previewFinalState(raw)
	path := filepath.Join(t.TempDir(), "index.html")
	if err := writeHTMLOverview(path, ov, []SeasonInfo{{ID: id, Name: "Saison 3"}}, id, st, OverviewExtras{Schedule: rows}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"LIVE · aktueller Stand", "Aktueller Spieltag", "Ligatabelle", "Finalspieltag"} {
		if !strings.Contains(string(b), needle) {
			t.Fatalf("missing %s", needle)
		}
	}
	if strings.Contains(string(b), "≥0*") || strings.Contains(string(b), "mindestens ein Match hat unvollständige Scoring-Daten") {
		t.Fatal("false incomplete scoring for empty season")
	}
	for _, p := range ov.Players {
		if !p.ScoringKnown["oneEighties"] || !p.ScoringComplete {
			t.Fatal("unknown zero scores")
		}
		if !strings.Contains(string(b), p.Name) || p.Matches != 0 {
			t.Fatalf("invalid %v", p)
		}
	}
}
