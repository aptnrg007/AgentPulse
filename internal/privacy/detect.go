// Package privacy finds secrets, redacts them and applies the capture policy.
package privacy

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Hit is one secret found in a string. Start and End delimit the secret itself,
// not the text that identified it.
type Hit struct {
	Rule       string
	Start, End int

	rank int // the rule's position in rules
}

// rule finds one kind of secret. Matching the whole text with a regexp per rule
// is too slow, so each rule names literal anchors, and its pattern is only tried
// where one occurs.
type rule struct {
	id string
	// anchors are lower case; the text is searched case-insensitively.
	anchors []string
	// pattern is matched at the anchor. If it has a group, the group is the
	// secret; otherwise the whole match is.
	pattern *regexp.Regexp
	// word requires that no letter or digit precedes the anchor.
	word bool
	// keepPrefix says the first characters are a public marker of the format.
	keepPrefix bool
	// needs, if set, is characters one of which the pattern requires within
	// reach bytes of the anchor. Checking is much cheaper than matching.
	needs string
	reach int
	// window, if set, bounds how far the pattern may look. It keeps patterns
	// that search along a command line from taking quadratic time.
	window int
	// accept, if set, filters matches by the secret.
	accept func(secret string) bool
}

func re(pattern string) *regexp.Regexp { return regexp.MustCompile(`\A(?:` + pattern + `)`) }

// assignment matches what separates a name from its value, including JSON and
// escaped quotes.
const assignment = `(?:\\?["'])?[ \t]{0,8}(?::=|=>|=|:)[ \t]{0,8}(?:\\?["'])?`

var rules = []rule{
	{id: "secret.private_key", anchors: []string{"-----begin"}, keepPrefix: true,
		// Through the END line, or everything if the block is cut short.
		pattern: re(`(?s)-----BEGIN [A-Z0-9 ]{0,40}PRIVATE KEY(?: BLOCK)?-----(?:.*?-----END [A-Z0-9 ]{0,40}PRIVATE KEY(?: BLOCK)?-----|.*)`)},
	{id: "secret.aws_access_key", anchors: []string{"akia", "asia"}, word: true, keepPrefix: true,
		pattern: re(`(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{id: "secret.aws_secret_key", anchors: []string{"aws_secret", "secretaccesskey", "secret_access_key"},
		pattern: re(`(?i:aws_secret_access_key|aws_secret_key|secret_?access_?key)(?:` + assignment + `|[ \t]+)([A-Za-z0-9/+=]{40})`)},
	{id: "secret.github_token", anchors: []string{"ghp_", "gho_", "ghs_", "ghu_", "ghr_", "github_pat_"}, word: true, keepPrefix: true,
		pattern: re(`(?:gh[pousr]_[A-Za-z0-9]{20,255}|github_pat_[A-Za-z0-9_]{22,255})`)},
	{id: "secret.slack_token", anchors: []string{"xox", "xapp-"}, word: true, keepPrefix: true,
		pattern: re(`(?:xox[abposr]|xapp)-[A-Za-z0-9-]{10,}`)},
	{id: "secret.stripe_key", anchors: []string{"sk_live_", "sk_test_", "rk_live_", "rk_test_"}, word: true, keepPrefix: true,
		pattern: re(`[sr]k_(?:live|test)_[A-Za-z0-9]{16,}`)},
	{id: "secret.google_api_key", anchors: []string{"aiza"}, word: true, keepPrefix: true,
		pattern: re(`AIza[0-9A-Za-z_-]{35}`)},
	{id: "secret.anthropic_key", anchors: []string{"sk-ant-"}, word: true, keepPrefix: true,
		pattern: re(`sk-ant-[A-Za-z0-9_-]{20,}`)},
	{id: "secret.openai_key", anchors: []string{"sk-"}, word: true, keepPrefix: true,
		pattern: re(`sk-(?:proj-|svcacct-|admin-)?[A-Za-z0-9_-]{20,}`),
		// Rules out long hyphenated words.
		accept: func(secret string) bool {
			return strings.ContainsFunc(secret, unicode.IsDigit) && strings.ContainsFunc(secret, unicode.IsUpper)
		}},
	{id: "secret.jwt", anchors: []string{"eyj"}, word: true, keepPrefix: true,
		pattern: re(`eyJ[A-Za-z0-9_-]{5,}\.eyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]*`)},
	{id: "secret.url_password", anchors: []string{"://"}, needs: "@", reach: 4096,
		pattern: re(`://[^/\s:@"'?#]*:([^/\s"'?#]+)@`),
		accept:  func(secret string) bool { return !isPlaceholder(secret) }},
	{id: "secret.bearer_token", anchors: []string{"bearer "}, word: true,
		pattern: re(`(?i:bearer) +([A-Za-z0-9._~+/-]{16,}=*)`),
		accept:  func(secret string) bool { return looksRandom(secret) }},
	{id: "secret.assignment", anchors: []string{"password", "passwd", "secret", "token", "api_key", "apikey", "api-key"},
		needs: "=:", reach: 48,
		// The name may go on, as in SECRET_KEY or token_v2.
		pattern: re(`(?i:password|passwd|secret|token|api[_-]?key)[A-Za-z0-9_-]{0,20}` + assignment + `([^\s"'\\,;&<>]{8,})`),
		accept:  func(secret string) bool { return looksRandom(secret) }},
	// A command-line flag takes its value after a space.
	{id: "secret.assignment", anchors: []string{"--password", "--token", "--secret", "--api-key", "--apikey"},
		pattern: re(`--[A-Za-z-]{1,20}[ \t]+(?:\\?["'])?([^\s"'\\,;&<>-][^\s"'\\,;&<>]{7,})`),
		accept:  func(secret string) bool { return looksRandom(secret) }},
	// Passwords given to particular commands. These need not look random: the
	// position says what they are.
	{id: "secret.curl_user", anchors: []string{"curl"}, word: true, needs: ":", reach: 1024, window: 1024,
		pattern: re(`curl\b[^\n|;]*?[ \t](?:-[A-Za-z]*u[ \t]*|--user(?:=|[ \t]+))["']?[^\s:"'$]*:([^\s"']+)`),
		accept:  func(secret string) bool { return !isPlaceholder(secret) }},
	{id: "secret.basic_auth", anchors: []string{"basic "}, word: true,
		pattern: re(`(?i:basic) +([A-Za-z0-9+/]{4,}={0,2})`),
		accept:  isUserPassword},
	{id: "secret.mysql_password", anchors: []string{"mysql", "mariadb"}, word: true, needs: "p", reach: 512, window: 512,
		// Joined to the flag: after a space comes the database name.
		pattern: re(`(?:mysql(?:dump|admin|import)?|mariadb(?:-dump)?)(?:[ \t][^\n|;&]*?)?[ \t]-p["']?([^\s"']+)`),
		accept:  func(secret string) bool { return !isPlaceholder(secret) }},
	{id: "secret.sshpass", anchors: []string{"sshpass"}, word: true, window: 512,
		pattern: re(`sshpass[ \t]+(?:-v[ \t]+)?-p[ \t]*["']?([^\s"']+)`),
		accept:  func(secret string) bool { return !isPlaceholder(secret) }},
	{id: "secret.env_password", anchors: []string{"_pass", "_pwd", "password"}, needs: "=", reach: 24,
		// Upper case only: these are environment variables, not code.
		pattern: re(`(?:_PASS|_PWD|PASSWORD)=["']?([^\s"'\\;&|<>]{3,})`),
		accept:  isEnvValue},
	// What is called a password need not look random: written as name=value, or
	// quoted, it is taken as one.
	{id: "secret.assignment", anchors: []string{"password", "passwd", "pwd="},
		needs: "=", reach: 16,
		pattern: re(`(?i:password|passwd|pwd)=([^\s"'\\,;&<>()\[\]{}|]{3,64})`),
		accept:  isPasswordWord},
	{id: "secret.assignment", anchors: []string{"password", "passwd"}, needs: `"'`, reach: 24,
		pattern: re(`(?i:password|passwd)(?:\\?["'])?[ \t]{0,4}[:=][ \t]{0,4}\\?["']([^"'\\\s]{3,64})\\?["']`),
		accept:  isPasswordWord},
	// A password piped to a command that reads one.
	{id: "secret.piped_password", anchors: []string{"echo", "printf"}, word: true, needs: "|", reach: 256, window: 512,
		pattern: re(`(?:echo|printf)[ \t]+(?:-[neE]+[ \t]+|["']%s(?:\\n)?["'][ \t]+)?["']?([^"'|\n]*[^"'|\n \t])["']?[ \t]*` +
			`\|[ \t]*(?:sudo[ \t]+(?:-[A-Za-z]+[ \t]+)*-[A-Za-z]*S\b|(?:sudo[ \t]+)?(?:chpasswd\b|passwd[ \t]+--stdin)|[^|\n;&]*--pass(?:word|wd)-stdin)`),
		accept: func(secret string) bool { return !isPlaceholder(secret) }},
}

// notPasswords are words that follow "password" in code and forms.
var notPasswords = map[string]bool{
	"password": true, "passwd": true, "pwd": true, "pass": true, "string": true, "str": true, "text": true,
	"none": true, "null": true, "nil": true, "undefined": true, "true": true, "false": true,
	"required": true, "optional": true, "hidden": true, "input": true, "value": true, "empty": true,
}

var (
	snakeCase = regexp.MustCompile(`^[a-z]+(?:_[a-z]+)+$`)
	camelCase = regexp.MustCompile(`^[a-z]+(?:[A-Z][a-z]+)+$`)
)

// isPasswordWord tells a password from a placeholder, a variable, a path or the
// words that code puts after the name.
func isPasswordWord(v string) bool {
	if isPlaceholder(v) || notPasswords[strings.ToLower(v)] || strings.ContainsAny(v, "()") ||
		attributeAccess.MatchString(v) || snakeCase.MatchString(v) || camelCase.MatchString(v) {
		return false
	}
	for _, prefix := range []string{"/", "./", "../", "~/"} {
		if strings.HasPrefix(v, prefix) {
			return false
		}
	}
	return strings.ContainsFunc(v, unicode.IsLetter)
}

// isUserPassword reports base64 that decodes to "user:password".
func isUserPassword(v string) bool {
	data, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		data, err = base64.RawStdEncoding.DecodeString(v)
	}
	return err == nil && utf8.Valid(data) && bytes.IndexByte(data, ':') >= 0 &&
		bytes.IndexFunc(data, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

// isEnvValue rules out references, paths and switches.
func isEnvValue(v string) bool {
	if isPlaceholder(v) || strings.ContainsAny(v, "()") || v == "true" || v == "false" {
		return false
	}
	for _, prefix := range []string{"/", "./", "../", "~/"} {
		if strings.HasPrefix(v, prefix) {
			return false
		}
	}
	return strings.ContainsFunc(v, unicode.IsLetter)
}

// redactedMark starts the replacement text, so redacted text is not hit again.
const redactedMark = "…[REDACTED:"

// isPlaceholder reports values that stand for a secret without being one.
func isPlaceholder(v string) bool {
	return strings.Contains(v, redactedMark) || strings.Contains(v, "[REDACTED") ||
		strings.HasPrefix(v, "$") || strings.HasPrefix(v, "{") || strings.HasPrefix(v, "%") ||
		strings.Trim(v, "*xX.") == ""
}

var attributeAccess = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)+$`)

// looksRandom tells a credential from code, paths and ordinary words.
func looksRandom(v string) bool {
	if isPlaceholder(v) || strings.ContainsAny(v, "()[]") || attributeAccess.MatchString(v) {
		return false
	}
	for _, prefix := range []string{"/", "./", "../", "~/", "http://", "https://"} {
		if strings.HasPrefix(v, prefix) {
			return false
		}
	}
	// Words and identifiers have no digit or symbol; numbers have no letter.
	letter := strings.ContainsFunc(v, unicode.IsLetter)
	digit := strings.ContainsFunc(v, unicode.IsDigit)
	symbol := strings.ContainsAny(v, "!@#$%^*+=?|")
	return letter && (digit || symbol) && entropy(v) >= 2.75
}

// entropy is the Shannon entropy of v in bits per byte.
func entropy(v string) float64 {
	var count [256]int
	for i := range len(v) {
		count[v[i]]++
	}
	bits := 0.0
	for _, n := range count {
		if n > 0 {
			p := float64(n) / float64(len(v))
			bits -= p * math.Log2(p)
		}
	}
	return bits
}

type anchorRef struct {
	anchor string
	rule   int
}

// anchorsByByte indexes the anchors by first byte, so one pass over the text
// finds them all.
var anchorsByByte = func() (index [256][]anchorRef) {
	for i, r := range rules {
		for _, a := range r.anchors {
			index[a[0]] = append(index[a[0]], anchorRef{a, i})
		}
	}
	return index
}()

// Scan returns the secrets in s, in order and without overlaps.
func Scan(s string) []Hit {
	lower := asciiLower(s)
	var hits []Hit
	// done is where each rule's last secret ended: anything starting inside it
	// is part of it.
	done := make([]int, len(rules))
	for at := range len(lower) - 1 {
		for _, ref := range anchorsByByte[lower[at]] {
			if lower[at+1] != ref.anchor[1] || at < done[ref.rule] || !strings.HasPrefix(lower[at:], ref.anchor) {
				continue
			}
			if hit, ok := rules[ref.rule].match(s, at); ok {
				hit.rank = ref.rule
				hits = append(hits, hit)
				done[ref.rule] = hit.End
			}
		}
	}
	return merge(hits)
}

// match tries the rule where one of its anchors occurs.
func (r *rule) match(s string, at int) (Hit, bool) {
	if r.word && !startsWord(s, at) {
		return Hit{}, false
	}
	if r.needs != "" && !strings.ContainsAny(s[at:min(len(s), at+r.reach)], r.needs) {
		return Hit{}, false
	}
	text := s[at:]
	if r.window > 0 && len(text) > r.window {
		text = text[:r.window]
	}
	m := r.pattern.FindStringSubmatchIndex(text)
	if m == nil {
		return Hit{}, false
	}
	if len(m) == 4 {
		m = m[2:]
	}
	start, end := at+m[0], at+m[1]
	if r.accept != nil && !r.accept(s[start:end]) {
		return Hit{}, false
	}
	return Hit{Rule: r.id, Start: start, End: end}, true
}

// merge sorts hits and joins overlapping ones. The earlier hit names the result;
// on a tie, the rule listed first, which is the more specific.
func merge(hits []Hit) []Hit {
	slices.SortFunc(hits, func(a, b Hit) int {
		return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(a.rank, b.rank))
	})
	out := hits[:0]
	for _, h := range hits {
		if n := len(out); n > 0 && h.Start < out[n-1].End {
			out[n-1].End = max(out[n-1].End, h.End)
			continue
		}
		out = append(out, h)
	}
	return out
}

// Redact replaces each secret in s and returns how many it replaced.
func Redact(s string) (string, int) {
	hits := Scan(s)
	return replace(s, hits), len(hits)
}

func replace(s string, hits []Hit) string {
	if len(hits) == 0 {
		return s
	}
	var b strings.Builder
	end := 0
	for _, h := range hits {
		b.WriteString(s[end:h.Start])
		if keepsPrefix(h.Rule) && h.End-h.Start > 4 {
			b.WriteString(s[h.Start : h.Start+4])
		}
		b.WriteString(redactedMark + h.Rule + "]")
		end = h.End
	}
	b.WriteString(s[end:])
	return b.String()
}

func keepsPrefix(id string) bool {
	return slices.ContainsFunc(rules, func(r rule) bool { return r.id == id && r.keepPrefix })
}

// startsWord reports that s[at:] does not continue a run of letters and digits.
// An escape such as \n before it counts as a break.
func startsWord(s string, at int) bool {
	if at == 0 || !isAlnum(s[at-1]) {
		return true
	}
	return at >= 2 && s[at-2] == '\\' && strings.IndexByte("nrt", s[at-1]) >= 0
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// asciiLower lowers ASCII only, so that offsets stay valid.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
