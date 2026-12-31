package api

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/khensin166/JadiSah-Application/backend/internal/models"
)

func TestNormalizeSlug(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{input: "Sarah & Dimas 2026!", want: "sarah-dimas-2026"},
		{input: "  ---Alya   Bima--- ", want: "alya-bima"},
		{input: "raka_putri", want: "raka-putri"},
		{input: "!!!", want: ""},
	}

	for _, tc := range cases {
		if got := normalizeSlug(tc.input); got != tc.want {
			t.Errorf("normalizeSlug(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestParseWeddingDate(t *testing.T) {
	if dt, err := parseWeddingDate(nil); err != nil || dt != nil {
		t.Fatalf("expected (nil, nil), got (%v, %v)", dt, err)
	}

	empty := "   "
	if dt, err := parseWeddingDate(&empty); err != nil || dt != nil {
		t.Fatalf("expected (nil, nil) for blank date, got (%v, %v)", dt, err)
	}

	valid := "2026-12-12"
	dt, err := parseWeddingDate(&valid)
	if err != nil || dt == nil {
		t.Fatalf("expected valid parsed date, got (%v, %v)", dt, err)
	}
	if dt.Format(weddingDateLayout) != "2026-12-12" {
		t.Fatalf("expected 2026-12-12, got %s", dt.Format(weddingDateLayout))
	}

	invalid := "12/12/2026"
	if _, err := parseWeddingDate(&invalid); err == nil {
		t.Fatal("expected error for invalid date format")
	}
}

func TestDisplayPersonName(t *testing.T) {
	first := "Sarah"
	last := "Amanda"
	u := models.User{Email: "sarah@jadisah.id", FirstName: &first, LastName: &last}
	if got := displayPersonName(u); got != "Sarah Amanda" {
		t.Fatalf("expected Sarah Amanda, got %q", got)
	}

	emailOnly := models.User{Email: "dimas.prasetyo@jadisah.id"}
	if got := displayPersonName(emailOnly); got != "dimas.prasetyo" {
		t.Fatalf("expected dimas.prasetyo, got %q", got)
	}
}

func TestMapWeddingAndItemsToAPI(t *testing.T) {
	wid := uuid.New()
	dt := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	w := models.Wedding{
		ID:          wid,
		Title:       "The Wedding of Sarah & Dimas",
		BrideName:   "Sarah",
		GroomName:   "Dimas",
		WeddingDate: &dt,
		VenueName:   "The Dharmawangsa",
		Slug:        "sarah-dimas",
		TotalBudget: 175000000,
	}

	apiW := mapWeddingToAPI(w)
	if apiW.WeddingDate == nil || *apiW.WeddingDate != "2026-12-12" {
		t.Fatalf("expected wedding_date 2026-12-12, got %v", apiW.WeddingDate)
	}
	if apiW.Slug != "sarah-dimas" {
		t.Fatalf("expected slug sarah-dimas, got %s", apiW.Slug)
	}

	ev := models.WeddingEvent{
		ID:        uuid.New(),
		WeddingID: wid,
		Title:     "Akad Nikah",
		StartTime: "08:00 WIB",
		EndTime:   "10:00 WIB",
		Location:  "Masjid",
		Status:    models.EventUpcoming,
	}
	apiEv := mapWeddingEventToAPI(ev)
	if apiEv.Title != "Akad Nikah" || string(apiEv.Status) != "upcoming" {
		t.Fatalf("unexpected mapped event: %+v", apiEv)
	}

	task := models.ChecklistTask{
		ID:          uuid.New(),
		WeddingID:   wid,
		Title:       "Fitting baju",
		Category:    "Busana",
		DueDate:     "20 Okt 2026",
		IsCompleted: true,
	}
	apiTask := mapChecklistTaskToAPI(task)
	if !apiTask.IsCompleted || apiTask.Category != "Busana" {
		t.Fatalf("unexpected mapped checklist task: %+v", apiTask)
	}
}
