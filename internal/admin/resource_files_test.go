package admin

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func writeResourceFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestResourceFileLookup(t *testing.T) {
	parent := t.TempDir()
	work := filepath.Join(parent, "bin")
	rel := filepath.Join("ref", "paper_maps")
	workMaps, parentMaps := filepath.Join(work, rel), filepath.Join(parent, rel)
	for _, dir := range []string{workMaps, parentMaps} {
		if err := os.MkdirAll(filepath.Join(dir, "map_directory.webp"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeResourceFile(t, filepath.Join(dir, "map_both.webp"), []byte("map"))
	}
	writeResourceFile(t, filepath.Join(parentMaps, "map_parent.webp"), []byte("map"))
	if err := os.Mkdir(filepath.Join(workMaps, "map_skip.webp"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeResourceFile(t, filepath.Join(parentMaps, "map_skip.webp"), []byte("map"))
	t.Chdir(work)

	for _, tc := range []struct{ name, want string }{
		{"map_missing.webp", ""},
		{"map_directory.webp", ""},
		{"map_parent.webp", filepath.Join(parentMaps, "map_parent.webp")},
		{"map_both.webp", filepath.Join(workMaps, "map_both.webp")},
		{"map_skip.webp", filepath.Join(parentMaps, "map_skip.webp")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			found := tc.want != ""
			if got, ok := findPaperMap(tc.name); got != tc.want || ok != found {
				t.Errorf("findPaperMap = (%q, %t), want (%q, %t)", got, ok, tc.want, found)
			}
			if got, ok := findRefAsset("paper_maps", tc.name); got != tc.want || ok != found {
				t.Errorf("findRefAsset = (%q, %t), want (%q, %t)", got, ok, tc.want, found)
			}
			name := filepath.Join(rel, tc.name)
			got, err := findLocalFile(name)
			if got != tc.want || (err == nil) != found {
				t.Fatalf("findLocalFile = (%q, %v), want path %q", got, err, tc.want)
			}
			if !found {
				msg, ok := err.(localizedMessage)
				if !ok || msg.Key != "admin.api.file_missing" || msg.Variables["v0"] != name {
					t.Errorf("findLocalFile error = %#v", err)
				}
			}
		})
	}
}

func TestFindLocalFileExecutableFallback(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	work := filepath.Join(parent, "work")
	writeResourceFile(t, filepath.Join(work, "blocked"), []byte("file"))
	t.Chdir(work)

	// 用测试程序自身作只读样本，分别从可执行文件目录及其父目录命中。
	base := filepath.Base(exe)
	for _, name := range []string{base, filepath.Join(filepath.Base(filepath.Dir(exe)), base)} {
		if got, err := findLocalFile(name); err != nil || got != exe {
			t.Errorf("findLocalFile(%q) = (%q, %v), want %q", name, got, err, exe)
		}
	}

	// 工作目录的父目录优先于可执行文件目录；中间路径为普通文件时也应继续查找。
	for _, name := range []string{base, filepath.Join("blocked", "file.txt")} {
		want := filepath.Join(parent, name)
		writeResourceFile(t, want, []byte("parent"))
		if got, err := findLocalFile(name); err != nil || got != want {
			t.Errorf("findLocalFile(%q) = (%q, %v), want %q", name, got, err, want)
		}
	}
}

func TestResourceFileCandidates(t *testing.T) {
	root := t.TempDir()
	work, bin := filepath.Join(root, "work"), filepath.Join(root, "bin")
	const name = "README.md"
	local, parent, exe := filepath.Join(work, name), filepath.Join(root, name), filepath.Join(bin, name)
	pkg := filepath.Join(root, "package")
	for _, tc := range []struct {
		cwd, exeDir string
		want        []string
	}{
		{work, filepath.Join(pkg, "bin"), []string{local, parent, filepath.Join(pkg, "bin", name), filepath.Join(pkg, name)}},
		{work, bin, []string{local, parent, exe}},
		{work, work, []string{local, parent}},
		{"", bin, []string{exe, parent}},
		{work, "", []string{local, parent}},
		{"", "", nil},
	} {
		if got := resourceFileCandidates(tc.cwd, tc.exeDir, name); !slices.Equal(got, tc.want) {
			t.Errorf("resourceFileCandidates(%q, %q) = %q, want %q", tc.cwd, tc.exeDir, got, tc.want)
		}
	}
	// 两个不同的根目录也可能在清理相对路径后指向同一个文件。
	got := resourceFileCandidates(work, bin, filepath.Join("..", name))
	if want := []string{parent, filepath.Join(filepath.Dir(root), name)}; !slices.Equal(got, want) {
		t.Errorf("清理后的候选路径 = %q, want %q", got, want)
	}
}
