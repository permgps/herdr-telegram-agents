package domain

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Redactor masks secrets in text before it leaves the machine: API keys,
// tokens, passwords, private keys and the bot token itself. It is pure and
// safe for concurrent use; the daemon builds one per process.
//
// A matched key keeps a recognisable prefix and its last four characters
// (`sk-…a1b2`), key=value pairs keep the key (`password=[redacted]`), and
// the bot token and private-key blocks vanish whole (`[redacted]`). Every
// pattern carries a minimum length so ordinary words are left alone.
type Redactor struct {
	exact []*regexp.Regexp
}

// RedactionStats counts replacements per pattern name.
type RedactionStats map[string]int

// Total is the number of replacements across every pattern.
func (s RedactionStats) Total() int {
	n := 0
	for _, c := range s {
		n += c
	}
	return n
}

// String renders the counts as `name=count` pairs in name order, for logs.
func (s RedactionStats) String() string {
	names := make([]string, 0, len(s))
	for name := range s {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, fmt.Sprintf("%s=%d", name, s[name]))
	}
	return strings.Join(parts, " ")
}

// redactedMark replaces a secret that must not stay recognisable.
const redactedMark = "[redacted]"

// exactMinLen is the shortest exact secret worth replacing; anything
// shorter would mask ordinary text.
const exactMinLen = 8

// keepEndsTail is how many trailing characters a masked key keeps.
const keepEndsTail = 4

type redactMode int

const (
	// redactWhole replaces the whole match with redactedMark.
	redactWhole redactMode = iota
	// redactKeepEnds keeps group 1 (the prefix) and the last four
	// characters of the match, with an ellipsis between.
	redactKeepEnds
	// redactKeyValue replaces the last group (the value) with redactedMark
	// and keeps the rest of the match: the key and separator before it and
	// anything after it (the `@` of URL credentials).
	redactKeyValue
)

type redactRule struct {
	name string
	re   *regexp.Regexp
	mode redactMode
	// plausible, when set, keeps only the matches whose value (the last
	// group) it accepts; the others are left alone.
	plausible func(value string) bool
	// wrapped marks a keep-ends token whose pattern lets soft wraps sit
	// between its characters (wrapRun); unwrap decides which of them are
	// really inside the token.
	wrapped bool
}

// softWrap is the break a terminal inserts when it wraps a long line: a
// newline with the pane's indentation around it. Token patterns allow it
// between any two characters.
const softWrap = `(?:[ \t]*\r?\n[ \t]*)?`

// wrapRun is a run of characters of class cls with the quantifier quant,
// any of them after a soft wrap: a token the terminal wrapped is masked
// whole, not only up to the end of its first line.
func wrapRun(cls, quant string) string {
	return `(?:` + softWrap + cls + `)` + quant
}

// secretKey is a key whose value is masked; the keyword may sit inside a
// longer name (DB_PASSWORD, client_secret, access_token).
const secretKey = `[A-Za-z0-9_.-]*(?:password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|credentials?)[A-Za-z0-9_.-]*`

// mdDecor is the Markdown an agent wraps a key or value in: bold, italics
// or a code span. Redaction runs on the raw Markdown, before rendering.
const mdDecor = "[*_`]{0,2}"

// secretValue is a masked value: eight characters or more, not starting
// with `[` (a mark already placed). Quotes, `&` (the next query parameter)
// and a backtick (the end of a code span) end it.
const secretValue = "[^\\s'\"\\[&`][^\\s'\"&`]{7,}"

// redactRules run in order on the output of the previous rule; a
// replacement never matches a later rule because the ellipsis and the
// mark are outside every character class. Names may repeat: their counts
// merge in the stats.
var redactRules = []redactRule{
	{"privatekey", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z ]*PRIVATE KEY-----|\z)`), redactWhole, nil, false},
	// A token in a Bot API URL follows "bot" with no word boundary
	// (/bot<id>:<secret>/getMe); the "bot" stays.
	{"telegram", regexp.MustCompile(`(?:\bbot|\b)(\d(?:` + softWrap + `\d){7,9}` + softWrap + `:(?:` + softWrap + `[A-Za-z0-9_-]){35})\b`), redactKeyValue, nil, false},
	// URL credentials run before keyvalue so a key-like user name does not
	// swallow the host. The user may be empty (redis://:password@host).
	{"urlcreds", regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://[^\s:/@]*:)([^\s@/\[][^\s@/]*)@`), redactKeyValue, nil, false},
	// A password glued to -p on a mysql-family command line
	// (mysql -u root -pSECRET; a bare -p prompts, -P is the port), and
	// sshpass -p SECRET.
	{"cmdpassword", regexp.MustCompile(`\b((?:mysql|mysqldump|mysqladmin|mariadb)\b[^\n|;&]*?\s-p)([^\s'"\[][^\s'"]*)`), redactKeyValue, nil, false},
	{"cmdpassword", regexp.MustCompile(`\b(sshpass\s+(?:-[^p\s]\S*\s+)*-p\s*['"]?)([^\s'"\[][^\s'"]*)`), redactKeyValue, nil, false},
	// A JSON key's closing quote or the Markdown around a key
	// (**API_KEY**:, `DB_PASSWORD`=) may precede the separator.
	{"keyvalue", regexp.MustCompile(`(?i)\b(` + secretKey + `)(["']?` + mdDecor + `\s*[=:]\s*['"]?` + mdDecor + `)(` + secretValue + `)`), redactKeyValue, nil, false},
	// A Markdown table row `| API_TOKEN | value |`. Header rows name such
	// keys too (`| Token | Description |`), so a value of letters only is
	// left alone.
	{"keyvalue", regexp.MustCompile(`(?i)(\|[ \t]*` + mdDecor + secretKey + mdDecor + `[ \t]*\|[ \t]*` + mdDecor + `)(` + secretValue + `)` + mdDecor + `[ \t]*\|`), redactKeyValue, notOnlyLetters, false},
	{"openai", regexp.MustCompile(`\b(sk-)` + wrapRun(`[A-Za-z0-9_-]`, `{20,}`)), redactKeepEnds, nil, true},
	{"github", regexp.MustCompile(`\b(gh[poushr]_)` + wrapRun(`[A-Za-z0-9]`, `{36,}`)), redactKeepEnds, nil, true},
	{"github", regexp.MustCompile(`\b(github_pat_)` + wrapRun(`[A-Za-z0-9_]`, `{22,}`)), redactKeepEnds, nil, true},
	{"aws", regexp.MustCompile(`\b((?:AKIA|ASIA))` + wrapRun(`[A-Z0-9]`, `{16}`) + `\b`), redactKeepEnds, nil, true},
	{"slack", regexp.MustCompile(`\b(xox[abeprs]-|xapp-)` + wrapRun(`[A-Za-z0-9-]`, `{10,}`)), redactKeepEnds, nil, true},
	{"slack", regexp.MustCompile(`\b(https://hooks\.slack\.com/(?:services|workflows|triggers)/)` + wrapRun(`[A-Za-z0-9/_-]`, `{20,}`)), redactKeepEnds, nil, true},
	{"gitlab", regexp.MustCompile(`\b(glpat-)` + wrapRun(`[A-Za-z0-9_-]`, `{20,}`)), redactKeepEnds, nil, true},
	{"google", regexp.MustCompile(`\b(AIza)` + wrapRun(`[0-9A-Za-z_-]`, `{35}`) + `\b`), redactKeepEnds, nil, true},
	{"huggingface", regexp.MustCompile(`\b(hf_)` + wrapRun(`[A-Za-z0-9]`, `{30,}`)), redactKeepEnds, nil, true},
	{"npm", regexp.MustCompile(`\b(npm_)` + wrapRun(`[A-Za-z0-9]`, `{36}`) + `\b`), redactKeepEnds, nil, true},
	{"pypi", regexp.MustCompile(`\b(pypi-)` + wrapRun(`[A-Za-z0-9_-]`, `{50,}`)), redactKeepEnds, nil, true},
	{"jwt", regexp.MustCompile(`\b(eyJ)` + wrapRun(`[A-Za-z0-9_-]`, `{10,}`) + softWrap + `\.` + wrapRun(`[A-Za-z0-9_-]`, `{10,}`) + softWrap + `\.` + wrapRun(`[A-Za-z0-9_-]`, `{10,}`)), redactKeepEnds, nil, true},
	{"bearer", regexp.MustCompile(`(?i)\b(Bearer\s+)` + wrapRun(`[A-Za-z0-9._~+/=-]`, `{16,}`)), redactKeepEnds, nil, true},
	{"basic", regexp.MustCompile(`(?i)\b(Basic\s+)` + wrapRun(`[A-Za-z0-9+/=]`, `{12,}`)), redactKeepEnds, nil, true},
	{"stripe", regexp.MustCompile(`\b([sr]k_(?:live|test)_)` + wrapRun(`[A-Za-z0-9]`, `{16,}`)), redactKeepEnds, nil, true},
}

// notOnlyLetters accepts a value with a digit or a symbol in it.
func notOnlyLetters(value string) bool {
	return strings.IndexFunc(value, func(c rune) bool { return !unicode.IsLetter(c) }) >= 0
}

// NewRedactor returns a redactor that also replaces the given exact
// strings (the bot token), also when a terminal wrapped one across lines;
// empty or short ones are ignored.
func NewRedactor(secrets ...string) *Redactor {
	r := &Redactor{}
	for _, s := range secrets {
		if len(s) < exactMinLen {
			continue
		}
		chars := make([]string, 0, len(s))
		for _, c := range s {
			chars = append(chars, regexp.QuoteMeta(string(c)))
		}
		r.exact = append(r.exact, regexp.MustCompile(strings.Join(chars, softWrap)))
	}
	return r
}

// Redact returns text with every secret masked and the counts per pattern.
// An empty stats map means the text came back unchanged.
func (r *Redactor) Redact(text string) (string, RedactionStats) {
	text, stats := r.RedactExact(text)
	if text == "" {
		return text, stats
	}
	for _, rule := range redactRules {
		text = rule.apply(text, stats)
	}
	return text, stats
}

// RedactExact masks only the exact secrets given to NewRedactor (the bot
// token). It runs even when the owner turned pattern redaction off.
func (r *Redactor) RedactExact(text string) (string, RedactionStats) {
	stats := RedactionStats{}
	if text == "" {
		return text, stats
	}
	for _, re := range r.exact {
		if n := len(re.FindAllStringIndex(text, -1)); n > 0 {
			text = re.ReplaceAllLiteralString(text, redactedMark)
			stats["exact"] += n
		}
	}
	return text, stats
}

// apply rewrites every match of the rule in one pass so a replacement is
// never re-matched by the same rule.
func (rule redactRule) apply(text string, stats RedactionStats) string {
	matches := rule.re.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	last := 0
	for _, m := range matches {
		if rule.wrapped {
			if m = rule.unwrap(text, m); m == nil {
				continue
			}
		}
		if rule.plausible != nil && !rule.plausible(text[m[len(m)-2]:m[len(m)-1]]) {
			continue
		}
		b.WriteString(text[last:m[0]])
		b.WriteString(rule.replacement(text, m))
		last = m[1]
		stats[rule.name]++
	}
	b.WriteString(text[last:])
	return b.String()
}

func (rule redactRule) replacement(text string, m []int) string {
	switch rule.mode {
	case redactKeepEnds:
		prefix := text[m[2]:m[3]]
		body := strings.Map(dropSpace, text[m[3]:m[1]])
		if len(body) < 2*keepEndsTail {
			return redactedMark
		}
		return prefix + "…" + body[len(body)-keepEndsTail:]
	case redactKeyValue:
		start, end := m[len(m)-2], m[len(m)-1]
		return text[m[0]:start] + redactedMark + text[end:m[1]]
	default:
		return redactedMark
	}
}

// dropSpace removes the soft wraps (and their indentation) from a masked
// token, so the kept tail is the token's own last characters.
func dropSpace(c rune) rune {
	if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
		return -1
	}
	return c
}

// unwrap returns the match of a wrapped token rule without the line breaks
// that are not inside the token, or nil when what is left is no token. A
// break is taken as a soft wrap inside the token only when the line before
// it is full (no space or tab before the newline: a terminal wraps a line
// that reached the pane's width) and the text after it, up to the next
// break or the end of the match, mixes digits with other characters: a
// random token's continuation nearly always does, while what starts the
// next line (export, the next key's name, a list number) does not. A
// wrapped token whose short tail fails this keeps that tail visible; that
// is the price of never swallowing the next line.
func (rule redactRule) unwrap(text string, m []int) []int {
	body := text[m[3]:m[1]]
	keep := len(body)
	for i := 0; i < len(body); i++ {
		if body[i] != '\n' {
			continue
		}
		j := i + 1
		for j < len(body) && (body[j] == ' ' || body[j] == '\t') {
			j++
		}
		k := j
		for k < len(body) && body[k] != '\n' {
			k++
		}
		before := strings.TrimSuffix(body[:i], "\r")
		cont := body[j:k]
		full := before != "" && before[len(before)-1] != ' ' && before[len(before)-1] != '\t'
		mixed := strings.ContainsAny(cont, "0123456789") && strings.Trim(cont, "0123456789") != ""
		if !full || !mixed {
			keep = len(strings.TrimRight(body[:i], " \t\r"))
			break
		}
	}
	if keep == len(body) {
		return m
	}
	end := m[3] + keep
	sub := rule.re.FindStringSubmatchIndex(text[m[0]:end])
	if sub == nil || sub[0] != 0 {
		return nil
	}
	for i := range sub {
		if sub[i] >= 0 {
			sub[i] += m[0]
		}
	}
	return sub
}
