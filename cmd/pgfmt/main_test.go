package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sirmspencer/pgfmt/format"
)

func writeSettings(t *testing.T, dir, json string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, configName), []byte(json), 0o644); err != nil {
		t.Fatal(err)
	}
}

// setHome points os.UserHomeDir at dir: it reads HOME, or USERPROFILE on windows
func setHome(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
}

func newSettings() *settings {
	return &settings{found: map[string]format.Options{}}
}

// learn: t.Setenv changes an environment variable for one test and restores it afterwards;
// learn: setHome uses it so each test gets its own home directory.
func TestSettingsLayers(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	writeSettings(t, home, `{"indent": 4, "align": false}`)
	project := filepath.Join(home, "project")
	writeSettings(t, project, `{"indent": 3, "clauseListLimit": 1}`)
	writeSettings(t, filepath.Join(project, "sub"), `{"clauseListLimit": 2}`)

	opts, err := newSettings().forFile(filepath.Join(project, "sub", "a.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if opts.Indent != 3 || opts.ClauseListLimit != 2 || opts.Align || opts.ParenListLimit != 3 {
		t.Errorf("got indent %d, clauseListLimit %d, align %v, parenListLimit %d; want 3, 2, false, 3",
			opts.Indent, opts.ClauseListLimit, opts.Align, opts.ParenListLimit)
	}
}

func TestSettingsHomeOutsideHome(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	writeSettings(t, home, `{"indent": 4}`)

	opts, err := newSettings().forFile(filepath.Join(t.TempDir(), "a.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if opts.Indent != 4 {
		t.Errorf("indent = %d, want 4 from the home settings", opts.Indent)
	}
}

func TestSettingsLayersKeepListsSeparate(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	writeSettings(t, home, `{"migrationPaths": ["db/migrate", "migration"]}`)
	writeSettings(t, filepath.Join(home, "project"), `{"migrationPaths": ["sql/up"]}`)

	config := newSettings()
	inner, err := config.forFile(filepath.Join(home, "project", "a.sql"))
	if err != nil {
		t.Fatal(err)
	}
	outer, err := config.forFile(filepath.Join(home, "b.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if len(inner.MigrationPaths) != 1 || inner.MigrationPaths[0] != "sql/up" {
		t.Errorf("project migrationPaths = %v, want [sql/up]", inner.MigrationPaths)
	}
	if len(outer.MigrationPaths) != 2 || outer.MigrationPaths[0] != "db/migrate" {
		t.Errorf("home migrationPaths = %v, want [db/migrate migration]", outer.MigrationPaths)
	}
}

func TestExplicitConfigIgnoresOtherFiles(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	writeSettings(t, home, `{"indent": 4}`)
	explicit := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(explicit, []byte(`{"align": false}`), 0o644); err != nil {
		t.Fatal(err)
	}

	config := newSettings()
	config.explicit = explicit
	opts, err := config.forFile(filepath.Join(home, "a.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if opts.Indent != 2 || opts.Align {
		t.Errorf("got indent %d, align %v; want 2, false", opts.Indent, opts.Align)
	}
}

func TestSettingsReportBadHomeFile(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	writeSettings(t, home, `{"indnet": 4}`)

	if _, err := newSettings().forFile(filepath.Join(t.TempDir(), "a.sql")); err == nil {
		t.Error("no error for a misspelled setting in the home file")
	}
}
