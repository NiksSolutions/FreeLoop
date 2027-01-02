package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/netguard"
)

// SKL-006: a skill installs from a git URL pinned to a commit; "check for
// updates" shows the diff of a newer commit; update and rollback each leave
// the skill loadable; a ref pins an older commit; local-only mode refuses
// remote repositories.
func TestSkillsFromGit(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q")
	gitIn(t, repo, "config", "user.name", "t")
	gitIn(t, repo, "config", "user.email", "t@t")
	write := func(body string) string {
		os.MkdirAll(filepath.Join(repo, "greet"), 0o755)
		os.WriteFile(filepath.Join(repo, "greet", "SKILL.md"), []byte("---\nname: greet\ndescription: Greets people.\n---\n"+body), 0o644)
		gitIn(t, repo, "add", "-A")
		gitIn(t, repo, "commit", "-qm", body)
		return strings.TrimSpace(gitIn(t, repo, "rev-parse", "HEAD"))
	}
	first := write("Say hello.\n")
	url := "file://" + repo

	e := openTest(t, t.TempDir())
	defer e.Close()
	if done, err := e.InstallSkills(ctx, url, previewed(t, e, url, "greet")); err != nil || len(done) != 1 {
		t.Fatalf("install = %v, %v", done, err)
	}
	body := func() string {
		b, _ := os.ReadFile(filepath.Join(e.dataDir, SkillsDir, "greet", "SKILL.md"))
		return string(b)
	}
	loadable := func() bool {
		list, _ := e.ListSkills(ctx, "")
		return slices.ContainsFunc(list.Skills, func(s SkillInfo) bool { return s.Name == "greet" })
	}
	list, _ := e.ListSkills(ctx, "")
	if i := slices.IndexFunc(list.Skills, func(s SkillInfo) bool { return s.Name == "greet" }); i < 0 || list.Skills[i].Installed == nil || list.Skills[i].Installed.Commit != first {
		t.Fatalf("skills = %+v", list.Skills)
	}

	write("Say hello and ask how they are.\n")
	c, err := e.CheckSkillUpdate(ctx, "greet")
	if err != nil || c.Status != "changed" || !strings.Contains(c.Diff, "+Say hello and ask how they are.") || !strings.Contains(c.Diff, "-Say hello.") {
		t.Fatalf("update check = %+v, %v", c, err)
	}
	// Audit #7: what the check showed is what is installed; a commit since is refused.
	write("Say hello and ask how they are.\nAnd something not seen.\n")
	if err := e.UpdateSkill(ctx, "greet", c.Digest); err == nil || strings.Contains(body(), "not seen") {
		t.Fatalf("installed a commit made after the check: %v, body %q", err, body())
	}
	gitIn(t, repo, "reset", "-q", "--hard", "HEAD~1")
	if err := e.UpdateSkill(ctx, "greet", c.Digest); err != nil || !strings.Contains(body(), "ask how they are") || !loadable() {
		t.Fatalf("update: %v, body %q", err, body())
	}
	if c, _ := e.CheckSkillUpdate(ctx, "greet"); c.Status != "same" {
		t.Errorf("after the update the check says %s", c.Status)
	}
	if err := e.RollbackSkill("greet"); err != nil || strings.Contains(body(), "ask how they are") || !loadable() {
		t.Fatalf("rollback: %v, body %q", err, body())
	}
	if err := e.RollbackSkill("greet"); err != nil || !strings.Contains(body(), "ask how they are") {
		t.Errorf("undoing the rollback: %v, body %q", err, body())
	}

	// A ref pins an older commit.
	e.RemoveSkill("greet")
	if _, err := e.InstallSkills(ctx, url+"#"+first, previewed(t, e, url+"#"+first, "greet")); err != nil || strings.Contains(body(), "ask how they are") {
		t.Errorf("pinned install: %v, body %q", err, body())
	}
	if _, err := e.PreviewSkills(ctx, url+"#no-such-branch"); err == nil {
		t.Error("a missing ref was accepted")
	}

	if left, _ := os.ReadDir(filepath.Join(e.dataDir, SkillsDir, ".clones")); len(left) != 0 {
		t.Errorf("checkouts left behind: %d", len(left))
	}

	netguard.SetLocalOnly(true)
	defer netguard.SetLocalOnly(false)
	if _, err := e.PreviewSkills(ctx, "https://example.com/skills.git"); err == nil || !strings.Contains(err.Error(), "local-only") {
		t.Errorf("a remote repository in local-only mode: %v", err)
	}
}

// SKL-006: the address of a skill as a browser shows it names its repository, ref
// and folder, and #ref:folder says the same for any repository.
func TestParseGitSource(t *testing.T) {
	t.Parallel()
	for src, want := range map[string]gitSource{
		"https://github.com/cloudflare/security-audit-skill":                                          {URL: "https://github.com/cloudflare/security-audit-skill"},
		"https://github.com/cloudflare/security-audit-skill/":                                         {URL: "https://github.com/cloudflare/security-audit-skill"},
		"https://github.com/cloudflare/security-audit-skill.git#v1":                                   {URL: "https://github.com/cloudflare/security-audit-skill.git", Ref: "v1"},
		"https://github.com/cloudflare/security-audit-skill/blob/main/skills/security-audit/SKILL.md": {URL: "https://github.com/cloudflare/security-audit-skill", Ref: "main", Dir: "skills/security-audit"},
		"https://github.com/cloudflare/security-audit-skill/tree/main/skills/security-audit/":         {URL: "https://github.com/cloudflare/security-audit-skill", Ref: "main", Dir: "skills/security-audit"},
		"https://github.com/cloudflare/security-audit-skill/tree/main":                                {URL: "https://github.com/cloudflare/security-audit-skill", Ref: "main"},
		"https://github.com/cloudflare/security-audit-skill/blob/main/SKILL.md":                       {URL: "https://github.com/cloudflare/security-audit-skill", Ref: "main"},
		"https://github.com/cloudflare/security-audit-skill/tree/main/skills#v2":                      {URL: "https://github.com/cloudflare/security-audit-skill", Ref: "v2", Dir: "skills"},
		"https://gitlab.example.com/group/sub/repo/-/tree/main/skills/audit":                          {URL: "https://gitlab.example.com/group/sub/repo", Ref: "main", Dir: "skills/audit"},
		"https://example.com/tree/blob/repo.git":                                                      {URL: "https://example.com/tree/blob/repo.git"},
		"git@github.com:cloudflare/security-audit-skill.git#feature/x:skills/security-audit":          {URL: "git@github.com:cloudflare/security-audit-skill.git", Ref: "feature/x", Dir: "skills/security-audit"},
		"file:///tmp/repo#:../../etc":                                                                 {URL: "file:///tmp/repo", Dir: "etc"},
	} {
		if got, ok := parseGitSource(src); !ok || got != want {
			t.Errorf("%s = %+v, %v, want %+v", src, got, ok, want)
		}
	}
	if _, ok := parseGitSource("https://token@github.com/a/b"); ok {
		t.Error("an address with a token in it was accepted")
	}
}

// SKL-006: a skill deep in a repository installs from its folder, and its update
// reads that folder again; a repository that keeps its skills in skills/ needs no
// folder named.
func TestSkillsFromAFolderOfARepository(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	gitIn(t, repo, "config", "user.name", "t")
	gitIn(t, repo, "config", "user.email", "t@t")
	write := func(body string) {
		os.MkdirAll(filepath.Join(repo, "skills", "audit"), 0o755)
		os.WriteFile(filepath.Join(repo, "README.md"), []byte("Skills.\n"), 0o644)
		os.WriteFile(filepath.Join(repo, "skills", "audit", "SKILL.md"), []byte("---\nname: audit\ndescription: Audits code.\n---\n"+body), 0o644)
		gitIn(t, repo, "add", "-A")
		gitIn(t, repo, "commit", "-qm", body)
	}
	write("Read the code.\n")
	url := "file://" + repo

	e := openTest(t, t.TempDir())
	defer e.Close()
	if done, err := e.InstallSkills(ctx, url+"#main:skills/audit", previewed(t, e, url+"#main:skills/audit", "audit")); err != nil || len(done) != 1 {
		t.Fatalf("install = %v, %v", done, err)
	}
	write("Read the code twice.\n")
	c, err := e.CheckSkillUpdate(ctx, "audit")
	if err != nil || c.Status != "changed" {
		t.Fatalf("update check = %+v, %v", c, err)
	}
	if err := e.UpdateSkill(ctx, "audit", c.Digest); err != nil {
		t.Fatalf("update: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(e.dataDir, SkillsDir, "audit", "SKILL.md")); !strings.Contains(string(b), "twice") {
		t.Errorf("after the update: %q", b)
	}

	if c, err := e.PreviewSkills(ctx, url); err != nil || len(c) != 1 || c[0].Name != "audit" {
		t.Errorf("the repository alone = %+v, %v", c, err)
	}
	if _, err := e.PreviewSkills(ctx, url+"#main:no/such"); err == nil || !strings.Contains(err.Error(), "no folder no/such") {
		t.Errorf("a folder that is not there: %v", err)
	}

	// A folder with more than is read of one source is there, and says what is wrong with
	// it. The skills in skills/ are found beside it all the same.
	many := filepath.Join(repo, "many")
	os.MkdirAll(many, 0o755)
	for i := range maxSourceFiles + 1 {
		if err := os.WriteFile(filepath.Join(many, strconv.Itoa(i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-qm", "many")
	if _, err := e.PreviewSkills(ctx, url+"#main:many"); !errors.Is(err, errSourceLimit) {
		t.Errorf("a folder with too many files: %v", err)
	}
	if c, err := e.PreviewSkills(ctx, url); err != nil || len(c) != 1 || c[0].Name != "audit" {
		t.Errorf("a large repository alone = %+v, %v", c, err)
	}
}
