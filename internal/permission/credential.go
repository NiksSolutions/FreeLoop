package permission

import (
	"regexp"
	"slices"
	"strings"
)

// "Allow always" everywhere writes a command into rules.yaml as it stands, where it
// stays in the clear, in backups too. A command that carries a password or a token is
// therefore not made a rule there (RuleFor), and one already there is marked
// (Rule.Credential). This reads the command's text for what usually is one. It is a
// guess from names and forms: a credential in no known form is not seen, and a word that
// only looks like one costs a rule for that one command, which then asks again (SEC-002).

// credentialKey is the end of the name of an option, a variable, a header or a key of a
// connection string whose value is a credential. A name may end in it, PGPASSWORD and
// db_password, but not go on after it: --password-file and --token-ttl name no value.
const credentialKey = `(?:pass(?:word|wd|phrase)|pwd|secret|token|bearer|authorization|api[_-]?key|access[_-]?key|account[_-]?key)`

var (
	// name=value and name:value with the value right behind: Password=x in a connection
	// string, ?access_token=x in a URL, --password=x, PGPASSWORD=x before a command. A
	// bare pass counts only as a whole word, so --bypass=true does not.
	credentialPair = regexp.MustCompile(`(?i)(?:` + credentialKey + `|(?:^|[^a-z])pass)[=:]["']?([^\s;&,'"]+)`)
	// --password x: an option and its value as the next word.
	credentialOption = regexp.MustCompile(`(?i)(?:^|\s)--?(?:[a-z0-9_-]*` + credentialKey + `|pass)\s+["']?([^\s'"]+)`)
	// "password": "x", as JSON and YAML write it.
	credentialQuoted = regexp.MustCompile(`(?i)` + credentialKey + `["']\s*:\s*["']([^"']+)["']`)
	// An Authorization header, and a bearer token wherever it stands.
	credentialHeader = regexp.MustCompile(`(?i)\bauthorization["']?\s*:\s*(?:(?:bearer|basic|token)\s+)?["']?([^\s'"]+)|\bbearer\s+([a-z0-9._~+/=-]{8,})`)
	// Any other header that carries one, X-Api-Key: x or Cookie: x, after curl's -H or
	// as a quoted word of its own, as HTTPie takes it. A header is written with a space
	// after its colon, which credentialPair does not read: "password:" before a file's
	// name is a search for the word, not a password.
	credentialOtherHeader = regexp.MustCompile(`(?i)(?:(?:-H|--header)[=\s]+["']?|["'])[a-z0-9-]*(?:token|key|secret|password|cookie|authorization)\s*:\s+(?:(?:bearer|basic|token)\s+)?([^\s'"]+)`)
	// scheme://user:password@host.
	credentialURL = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^/@\s:]*:([^/@\s]+)@`)
	// A key of a common service by its form, and a private key.
	credentialForm = regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|glpat-[A-Za-z0-9_-]{16,}|hf_[A-Za-z0-9]{20,}|npm_[A-Za-z0-9]{30,}|pypi-[A-Za-z0-9_-]{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|sk-[A-Za-z0-9_-]{20,}|sk_(?:live|test)_[A-Za-z0-9]{10,}|A[KS]IA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{30,}|ya29\.[A-Za-z0-9_-]{20,}|dop_v1_[a-f0-9]{20,}|shpat_[a-f0-9]{20,}|eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.)|-----BEGIN [A-Z ]*PRIVATE KEY-----`)
)

// CarriesCredential reports a command line that holds what looks like a password, a
// token or a key in the clear. A value that only says where one is does not count: a
// variable ($DB_PASS), a file or a path.
func CarriesCredential(cmd string) bool {
	cmd = joinLines(cmd)
	if credentialForm.MatchString(cmd) {
		return true
	}
	for _, re := range []*regexp.Regexp{credentialPair, credentialOption, credentialQuoted, credentialHeader, credentialOtherHeader, credentialURL} {
		for _, m := range re.FindAllStringSubmatch(cmd, -1) {
			if slices.ContainsFunc(m[1:], spelledOut) {
				return true
			}
		}
	}
	return false
}

// spelledOut reports a value that is the credential itself and not a place it comes
// from: a variable, a substitution, a placeholder, an option or a path.
func spelledOut(v string) bool {
	return v != "" && !strings.ContainsAny(v[:1], "$`%<{@*-/~.")
}
