package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSeasonStartIndependentAPI(t *testing.T) {
	dir := t.TempDir()
	s := &Server{config: Config{BasePath: dir}}
	league := "Eigene Liga"
	id := "new"
	old := "old"
	names := []string{"FLO", "HAUKE", "JULI", "MARCO", "MAXI", "SVEN"}
	if fixture := os.Getenv("LIGA_TEST_FIXTURE"); fixture != "" {
		for _, name := range []string{"Spielplan.csv", "Seasons.json"} {
			b, err := os.ReadFile(filepath.Join(fixture, name))
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
				t.Fatal(err)
			}
		}
		reg, err := s.ensureSeasonRegistry(league)
		if err != nil {
			t.Fatal(err)
		}
		id = reg.CurrentSeasonID
		old = reg.Seasons[0].ID
	} else {
		rows, err := generateSeasonSchedule(id, names)
		if err != nil {
			t.Fatal(err)
		}
		oldRows, err := generateSeasonSchedule(old, names)
		if err != nil {
			t.Fatal(err)
		}
		b, err := scheduleCSVBytes(append(oldRows, rows...))
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, "Spielplan.csv"), b, 0600); err != nil {
			t.Fatal(err)
		}
		reg := SeasonRegistry{Format: "autodarts-match-analytics-seasons", Version: 1, LeagueName: league, CurrentSeasonID: id, Seasons: []SeasonInfo{{ID: old, Name: "Saison 2", Closed: true, Champion: "MARCO"}, {ID: id, Name: "Saison 3", Active: true}}}
		if err = s.saveSeasonRegistryLocked(reg); err != nil {
			t.Fatal(err)
		}
	}
	before, _ := os.ReadFile(filepath.Join(dir, "Seasons.json"))
	planBefore, _ := os.ReadFile(filepath.Join(dir, "Spielplan.csv"))
	if _, err := s.ensureConfigured(); err != nil {
		t.Fatal(err)
	}
	// Historical match, not eligible for active-season counts.
	oldMatch := OverviewMatch{MatchID: newUUID(), SeasonID: old, UsageMode: "league", Matchday: 1, Players: []OverviewPlayer{{Name: "FLO", RealName: "FLO"}, {Name: "MARCO", RealName: "MARCO"}}, Score: []int{3, 1}, Winner: 0}
	raw, _ := json.Marshal(oldMatch)
	mf := MatchFile{Format: "autodarts-match-analytics-league-match", League: LeagueInfo{Name: league, SeasonID: old}, Match: raw}
	historical, _ := json.Marshal(mf)
	matchPath := filepath.Join(dir, "Matches", oldMatch.MatchID+".json")
	if err := os.WriteFile(matchPath, historical, 0600); err != nil {
		t.Fatal(err)
	}
	// Hold finalMu: schedule and health must not be blocked by final reconciliation.
	s.finalMu.Lock()
	done := make(chan *httptest.ResponseRecorder, 2)
	go func() {
		w := httptest.NewRecorder()
		s.handleSchedule(w, httptest.NewRequest("GET", "/api/schedule?league=Eigene%20Liga&season="+id, nil))
		done <- w
	}()
	go func() {
		w := httptest.NewRecorder()
		s.handleLeagueHealth(w, httptest.NewRequest("GET", "/api/health?league=Eigene%20Liga", nil))
		done <- w
	}()
	results := make([]*httptest.ResponseRecorder, 0, 2)
	for i := 0; i < 2; i++ {
		select {
		case w := <-done:
			results = append(results, w)
		case <-time.After(3 * time.Second):
			s.finalMu.Unlock()
			t.Fatal("schedule or health blocked by final mutex")
		}
	}
	s.finalMu.Unlock()
	foundSchedule, foundHealth := false, false
	for _, w := range results {
		if w.Code != 200 {
			t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
		}
		var result struct {
			OK           bool
			ScheduleRows []ScheduleRow
			Health       *LeagueHealth
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if !result.OK {
			t.Fatal(w.Body.String())
		}
		if result.Health != nil {
			foundHealth = true
			if !result.Health.OK {
				t.Fatal(w.Body.String())
			}
			if !strings.Contains(w.Body.String(), "0/30 Spiele · 6/6 Spieler") {
				t.Fatal(w.Body.String())
			}
		} else {
			foundSchedule = true
			if len(result.ScheduleRows) != 30 {
				t.Fatal(w.Body.String())
			}
			if err := validateSeasonSchedule(result.ScheduleRows, id, names); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !foundSchedule || !foundHealth {
		t.Fatal("missing result")
	}
	w := httptest.NewRecorder()
	s.handleFinals(w, httptest.NewRequest("GET", "/api/finals?league=Eigene%20Liga&season="+id, nil))
	var result struct {
		OK    bool
		Final FinalState
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || !result.OK || result.Final.Status != "locked" || result.Final.Progress.PlayerCount != 6 || result.Final.Progress.CompletedMatches != 0 || result.Final.Available || len(result.Final.SeasonAwards) != 0 {
		t.Fatal(w.Body.String())
	}
	// Deliberately unreadable JSON still yields a negative health check, not a false OK.
	if err := os.WriteFile(filepath.Join(dir, "Matches", "bad.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	s.handleLeagueHealth(w, httptest.NewRequest("GET", "/api/health?league=Eigene%20Liga", nil))
	var bad struct{ Health LeagueHealth }
	if err := json.Unmarshal(w.Body.Bytes(), &bad); err != nil {
		t.Fatal(err)
	}
	if bad.Health.OK || !strings.Contains(w.Body.String(), "1 Datei(en) nicht lesbar") {
		t.Fatal(w.Body.String())
	}
	after, _ := os.ReadFile(filepath.Join(dir, "Seasons.json"))
	planAfter, _ := os.ReadFile(filepath.Join(dir, "Spielplan.csv"))
	historicalAfter, _ := os.ReadFile(matchPath)
	if !bytes.Equal(before, after) || !bytes.Equal(planBefore, planAfter) || !bytes.Equal(historical, historicalAfter) {
		t.Fatal("input data changed")
	}
	if _, err := os.Stat(s.finalStatePath(id)); !os.IsNotExist(err) {
		t.Fatal("locked final should not be written")
	}
}
