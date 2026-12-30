package pi

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bydlak-ai/bydlak/internal/managedskills"
)

func TestBundledSkillsAcrossRoots(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", home)
	skills := (Options{}).skillsForRoot(t.TempDir())
	path := skillNamed(t, skills, "ce-work").FilePath
	if !filepath.IsAbs(path) || !strings.HasPrefix(path, home+string(filepath.Separator)) {
		t.Fatalf("expected an absolute path in the user cache, got %q", path)
	}
	for _, relative := range []string{"SKILL.md", "references/work-intake.md", "scripts/packs-resolve.py", "../../LICENSE"} {
		if data, err := os.ReadFile(filepath.Join(filepath.Dir(path), relative)); err != nil || len(data) == 0 {
			t.Errorf("unreadable bundled asset %q: %v", relative, err)
		}
	}
	script := filepath.Join(filepath.Dir(path), "scripts/packs-resolve.py")
	if info, err := os.Stat(script); err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Errorf("bundled script is not executable: %q (%v)", script, err)
	}
	prompt := formatSkillsForPrompt(skills)
	if !strings.Contains(prompt, "<location>"+escapeXML(path)+"</location>") {
		t.Errorf("missing bundled skill location %q from prompt", path)
	}
	if !skillNamed(t, skills, "ce-help").DisableModelInvocation || strings.Contains(prompt, "<name>ce-help</name>") {
		t.Error("manual-only skill should be discoverable but absent from the model skill index")
	}
	if got := skillNamed(t, (Options{}).skillsForRoot(t.TempDir()), "ce-work").FilePath; got != path {
		t.Errorf("cached path changed across roots: %q != %q", got, path)
	}
	files, err := fs.Glob(compoundEngineering, compoundEngineeringPath+"/skills/*/SKILL.md")
	if err != nil || len(files) != len(skills) {
		t.Errorf("loaded %d skills from %d embedded skill files (glob error: %v)", len(skills), len(files), err)
	}
}

func TestBundledSkillsPreserveOverrides(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", home)
	root, agentDir := t.TempDir(), t.TempDir()
	writeOverride := func(dir, name string) string {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name+".md")
		if err := os.WriteFile(path, []byte("---\ndescription: local override\n---\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	project := writeOverride(filepath.Join(root, projectSkillsDir), "ce-plan")
	writeOverride(filepath.Join(root, projectSkillsDir), "ce-work")
	user := writeOverride(filepath.Join(agentDir, "skills"), "ce-work")
	writeOverride(filepath.Join(agentDir, "skills"), "ce-debug")
	opts := Options{AgentDir: agentDir, ManagedSkills: ManagedSkillsSnapshot(root, root, []managedskills.Entry{
		{Name: "ce-debug", Instructions: "managed override"},
	})}
	skills := opts.skillsForRoot(root)
	if got := skillNamed(t, skills, "ce-work").FilePath; got != user {
		t.Errorf("user override path = %q, want %q", got, user)
	}
	if got := skillNamed(t, skills, "ce-plan").FilePath; got != project {
		t.Errorf("project override path = %q, want %q", got, project)
	}
	if got := skillNamed(t, skills, "ce-debug").CachedInstructions; got != "managed override" {
		t.Errorf("managed override instructions = %q", got)
	}
	skillNamed(t, skills, "ce-compound")
}

func skillNamed(t *testing.T, skills []Skill, name string) Skill {
	t.Helper()
	var found []Skill
	for _, skill := range skills {
		if skill.Name == name {
			found = append(found, skill)
		}
	}
	if len(found) != 1 {
		t.Fatalf("found %d skills named %q, want exactly one", len(found), name)
	}
	return found[0]
}
