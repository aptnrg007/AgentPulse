package privacy

import (
	"bufio"
	"math/rand/v2"
	"os"
	"strings"
	"testing"

	_ "github.com/aptnrg007/AgentPulse/internal/golden" // for -update
)

func lines(t testing.TB, path string) []string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []string
	s := bufio.NewScanner(f)
	for s.Scan() {
		if l := s.Text(); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

type positive struct{ rule, text, secret string }

func positives(t testing.TB) []positive {
	t.Helper()
	var out []positive
	for _, l := range lines(t, "testdata/secrets.txt") {
		rule, marked, ok := strings.Cut(l, "\t")
		marked = strings.ReplaceAll(marked, "~", "")
		before, rest, open := strings.Cut(marked, "⟦")
		secret, after, closed := strings.Cut(rest, "⟧")
		if !ok || !open || !closed {
			t.Fatalf("malformed line: %q", l)
		}
		out = append(out, positive{rule, before + secret + after, secret})
	}
	return out
}

func TestEverySecretIsRedacted(t *testing.T) {
	all := positives(t)
	if len(all) < 50 {
		t.Fatalf("only %d positive lines", len(all))
	}
	for _, p := range all {
		got, n := Redact(p.text)
		// What may survive: the public prefix, for formats that have one.
		leaked := p.secret
		if keepsPrefix(p.rule) {
			leaked = p.secret[4:]
		}
		if n == 0 || strings.Contains(got, leaked) {
			t.Errorf("%s not redacted:\n in %s\nout %s", p.rule, p.text, got)
			continue
		}
		// No run of 8 characters of the secret may survive either.
		for i := 0; i+8 <= len(leaked); i++ {
			if strings.Contains(got, leaked[i:i+8]) {
				t.Errorf("%s: part of the secret survived in %s", p.rule, got)
				break
			}
		}
		if again, m := Redact(got); m != 0 || again != got {
			t.Errorf("redaction is not stable: %s -> %s", got, again)
		}
	}
}

func TestRuleNames(t *testing.T) {
	for _, p := range positives(t) {
		var got []string
		for _, h := range Scan(p.text) {
			got = append(got, h.Rule)
		}
		// A provider's token inside a generic construct keeps its own name,
		// unless the construct starts earlier.
		if len(got) == 0 || !strings.Contains(strings.Join(got, " "), p.rule) {
			if p.rule == "secret.openai_key" && strings.Contains(p.text, "Bearer") {
				continue
			}
			t.Errorf("rules %v, want %s for %s", got, p.rule, p.text)
		}
	}
}

func TestFalsePositives(t *testing.T) {
	all := lines(t, "testdata/benign.txt")
	if len(all) < 50 {
		t.Fatalf("only %d benign lines", len(all))
	}
	var flagged []string
	for _, l := range all {
		if got, n := Redact(l); n > 0 {
			flagged = append(flagged, got)
		}
	}
	if len(flagged)*20 > len(all) {
		t.Errorf("%d of %d benign lines flagged, over 5%%", len(flagged), len(all))
	}
	for _, f := range flagged {
		t.Log("false positive:", f)
	}
}

func TestRedactForm(t *testing.T) {
	token := "ghp_" + strings.Repeat("a1B2", 9)
	pem := "-----BEGIN RSA " + "PRIVATE KEY-----"
	tests := []struct{ in, want string }{
		{"x " + token + " y", "x ghp_…[REDACTED:secret.github_token] y"},
		{"postgres://u:p4ss@h/db", "postgres://u:…[REDACTED:secret.url_password]@h/db"},
		{"password=Tr0ub4dor&x=1", "password=…[REDACTED:secret.assignment]&x=1"},
		// A block with no END line takes everything after it.
		{"a " + pem + " MIIEow tail", "a ----…[REDACTED:secret.private_key]"},
		{token + " " + token, "ghp_…[REDACTED:secret.github_token] ghp_…[REDACTED:secret.github_token]"},
		{"héllo ✓ nothing here", "héllo ✓ nothing here"},
	}
	for _, tt := range tests {
		if got, _ := Redact(tt.in); got != tt.want {
			t.Errorf("Redact(%q)\n got %q\nwant %q", tt.in, got, tt.want)
		}
	}
}

// text is realistic input of n bytes: code and prose with the odd anchor word.
func text(n int) string {
	words := strings.Fields(`func return if err != nil { } the a token password secret
		https://example.com/path eyJ sk- AKIA asia := = : "value" 0x1f deadbeef risk-free task`)
	r := rand.New(rand.NewPCG(1, 2))
	var b strings.Builder
	for b.Len() < n {
		b.WriteString(words[r.IntN(len(words))])
		b.WriteByte(" \n"[r.IntN(8)/7])
	}
	return b.String()[:n]
}

func BenchmarkScan256KB(b *testing.B) {
	s := text(256 << 10)
	b.SetBytes(int64(len(s)))
	for b.Loop() {
		Scan(s)
	}
}

func FuzzRedact(f *testing.F) {
	for _, p := range positives(f) {
		f.Add(p.text)
	}
	f.Fuzz(func(t *testing.T, s string) {
		end := 0
		for _, h := range Scan(s) {
			if h.Start < end || h.End <= h.Start || h.End > len(s) {
				t.Fatalf("bad hit %+v in %q", h, s)
			}
			end = h.End
		}
		Redact(s)
	})
}
