package config

import (
	"os"
	"path/filepath"
	"regexp"
	"sync"
)

// AgentFilesDir holds, for each preset with Files, the folder they are in.
const AgentFilesDir = "agent-files"

// fileName is a name of a preset's file: no path, and none that hides it.
var fileName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}$`)

// agentFiles keeps two sessions that start at once from writing the same files.
var agentFiles sync.Mutex

// AgentFilesFolder is where preset p's Files are, "" when it has none.
func AgentFilesFolder(dir string, p HarnessPreset) string {
	if len(p.Files) == 0 {
		return ""
	}
	return filepath.Join(dir, AgentFilesDir, p.ID)
}

// WriteAgentFiles puts p's Files where its agent is to read them, and nothing else there, and
// returns the folder. It can be read by whoever a container it is mounted in runs as; the data
// folder around it is the user's alone. The folder itself stays, as a container keeps it.
func WriteAgentFiles(dir string, p HarnessPreset) (string, error) {
	folder := AgentFilesFolder(dir, p)
	if folder == "" {
		return "", nil
	}
	agentFiles.Lock()
	defer agentFiles.Unlock()
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return "", err
	}
	if err := os.Chmod(folder, 0o755); err != nil {
		return "", err
	}
	there, err := os.ReadDir(folder)
	if err != nil {
		return "", err
	}
	for _, de := range there {
		if _, ok := p.Files[de.Name()]; !ok {
			if err := os.RemoveAll(filepath.Join(folder, de.Name())); err != nil {
				return "", err
			}
		}
	}
	for name, text := range p.Files {
		path := filepath.Join(folder, name)
		if b, err := os.ReadFile(path); err != nil || string(b) != text {
			if err := writeAtomic(path, []byte(text)); err != nil {
				return "", err
			}
		}
		if err := os.Chmod(path, 0o644); err != nil {
			return "", err
		}
	}
	return folder, nil
}
