package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
)

// A file the user chooses, to attach or to restore, that is a link to a file in another
// folder is read where it leads: it is read through an environment on its own folder,
// and a link out of that folder is not followed from the name (issue 113).
func TestAChosenFileThatIsALinkIsReadWhereItLeads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	sid := scriptedSession(t, e, t.TempDir())
	// Spelled as the system spells them, as a file dialog gives them: on a Mac /var is a
	// link to /private/var.
	dotfiles, _ := filepath.EvalSymlinks(t.TempDir())
	home, _ := filepath.EvalSymlinks(t.TempDir())
	os.WriteFile(filepath.Join(dotfiles, "zshrc"), []byte("export EDITOR=vi"), 0o600)
	link := filepath.Join(home, ".zshrc")
	if err := os.Symlink(filepath.Join(dotfiles, "zshrc"), link); err != nil {
		t.Fatal(err)
	}
	got, err := e.AttachFiles(ctx, sid, []string{link})
	if err != nil || len(got) != 1 || got[0].Kind != "text" || got[0].Text != "export EDITOR=vi" || got[0].Name != ".zshrc" {
		t.Errorf("attaching a link: %+v, %v", got, err)
	}

	backup := craftedBundle(t, map[string]string{config.FileName: "version: 1\n"})
	linked := filepath.Join(home, "backup.freeloop")
	if err := os.Symlink(backup, linked); err != nil {
		t.Fatal(err)
	}
	if _, err := e.PreviewConfig(ctx, linked); err != nil {
		t.Errorf("previewing a backup through a link: %v", err)
	}
}
