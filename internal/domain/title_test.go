package domain

import "testing"

func TestTidy(t *testing.T) {
	for in, want := range map[string]string{
		"get creatine":              "Get creatine",
		"  call   mum\n tomorrow. ": "Call mum tomorrow",
		"iPhone backup":             "iPhone backup",
		"navi.example.com is down":  "navi.example.com is down",
		"FFT notes":                 "FFT notes",
		"ask if i'm free on monday": "Ask if I'm free on Monday",
		"may march with sam":        "May march with sam",
		"“quiet” hour":              "“Quiet” hour",
		"5 pushups":                 "5 pushups",
		"wait...":                   "Wait...",
		"meet at 5 p.m.":            "Meet at 5 p.m.",
		"élan vital":                "Élan vital",
		"🧘 breathe":                 "🧘 breathe",
		"i":                         "I",
		"":                          "",
		"Already Fine (see tab)":    "Already Fine (see tab)",
	} {
		got := Tidy(in)
		if got != want {
			t.Errorf("Tidy(%q) = %q, want %q", in, got, want)
		}
		if again := Tidy(got); again != got {
			t.Errorf("not settled: %q then %q", got, again)
		}
	}
}
