package main

import (
	"encoding/csv"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestClassifyCode(t *testing.T) {
	tests := []struct {
		code string
		want int
	}{
		{"11", 1},
		{"96", 1},
		{"11.01", 2},
		{"12.71", 2},
		{"11.01.01", 3},
		{"96.71.10", 3},
		{"11.01.01.2001", 4},
		{"96.71.10.1004", 4},
		// Invalid cases
		{"", 0},
		{"1", 0},
		{"111", 0},
		{"1a", 0},
		{"11-01", 0},
		{"11.0", 0},
		{"11.01.1", 0},
		{"11.01.01.200", 0},
		{"11.01.01.20012", 0},
		{"11.01.01.200a", 0},
		{"ALTER TABLE wilayah_kodepos ENABLE KEYS", 0},
	}

	for _, tc := range tests {
		if got := classifyCode(tc.code); got != tc.want {
			t.Errorf("classifyCode(%q) = %d, want %d", tc.code, got, tc.want)
		}
	}
}

func readAllCSV(t *testing.T, path string) [][]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()

	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatalf("read csv %s: %v", path, err)
	}
	return rows
}

func TestExtract(t *testing.T) {
	tmp := t.TempDir()
	wilayahPath := filepath.Join(tmp, "wilayah.csv")
	kodePosPath := filepath.Join(tmp, "wilayah_kodepos.csv")
	outDir := filepath.Join(tmp, "out")

	wilayahContent := strings.Join([]string{
		"kode_wilayah, nama",
		`"11","Aceh"`,
		`"11.01","Kabupaten Aceh Selatan"`,
		`"11.01.02","Kluet Utara"`,
		`"11.01.02.2018","Pasi Kuala Ba'u"`,
		`"12.07.28.1007","Lubuk Pakam I,II"`,
		`"99.99.99.9999","Desa Tanpa Kode Pos"`,
	}, "\r\n") + "\r\n"

	// Sertakan UTF-8 BOM, spasi setelah koma, CRLF, baris kosong, dan sisa SQL.
	kodePosContent := "\xef\xbb\xbf" + strings.Join([]string{
		"kode_wilayah, kode_pos",
		`"11.01.02.2018", "23771"`,
		`"12.07.28.1007", "20514"`,
		"",
		"ALTER TABLE wilayah_kodepos ENABLE KEYS,",
		"",
		"SET FOREIGN_KEY_CHECKS=1,",
		"COMMIT,",
	}, "\r\n") + "\r\n"

	if err := os.WriteFile(wilayahPath, []byte(wilayahContent), 0o644); err != nil {
		t.Fatalf("write wilayah: %v", err)
	}
	if err := os.WriteFile(kodePosPath, []byte(kodePosContent), 0o644); err != nil {
		t.Fatalf("write kodepos: %v", err)
	}

	stats, err := Extract(Config{
		WilayahPath: wilayahPath,
		KodePosPath: kodePosPath,
		OutputDir:   outDir,
	})
	if err != nil {
		t.Fatalf("Extract() error: %v", err)
	}

	if stats.Provinsi != 1 || stats.KabupatenKota != 1 || stats.Kecamatan != 1 || stats.DesaKelurahan != 3 {
		t.Errorf("unexpected wilayah stats: %+v", stats)
	}
	if stats.KodePosLoaded != 2 {
		t.Errorf("KodePosLoaded = %d, want 2", stats.KodePosLoaded)
	}
	if stats.KodePosSkipped != 3 {
		t.Errorf("KodePosSkipped = %d, want 3 (3 SQL lines; blank lines skipped by csv.Reader)", stats.KodePosSkipped)
	}
	if stats.MissingKodePos != 1 {
		t.Errorf("MissingKodePos = %d, want 1", stats.MissingKodePos)
	}

	checks := []struct {
		file string
		want [][]string
	}{
		{
			file: fileProvinsi,
			want: [][]string{
				{"kode_wilayah", "nama"},
				{"11", "Aceh"},
			},
		},
		{
			file: fileKabupatenKota,
			want: [][]string{
				{"kode_wilayah", "nama"},
				{"11.01", "Kabupaten Aceh Selatan"},
			},
		},
		{
			file: fileKecamatan,
			want: [][]string{
				{"kode_wilayah", "nama"},
				{"11.01.02", "Kluet Utara"},
			},
		},
		{
			file: fileDesaKelurahan,
			want: [][]string{
				{"kode_wilayah", "nama", "kode_pos"},
				{"11.01.02.2018", "Pasi Kuala Ba'u", "23771"},
				{"12.07.28.1007", "Lubuk Pakam I,II", "20514"},
				{"99.99.99.9999", "Desa Tanpa Kode Pos", ""},
			},
		},
	}

	for _, c := range checks {
		got := readAllCSV(t, filepath.Join(outDir, c.file))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s mismatch:\ngot:  %v\nwant: %v", c.file, got, c.want)
		}
	}
}

func TestExtractInvalidCode(t *testing.T) {
	tmp := t.TempDir()
	wilayahPath := filepath.Join(tmp, "wilayah.csv")
	kodePosPath := filepath.Join(tmp, "wilayah_kodepos.csv")
	outDir := filepath.Join(tmp, "out")

	if err := os.WriteFile(wilayahPath, []byte("kode_wilayah,nama\n\"11.999\",\"Invalid\"\n"), 0o644); err != nil {
		t.Fatalf("write wilayah: %v", err)
	}
	if err := os.WriteFile(kodePosPath, []byte("kode_wilayah,kode_pos\n"), 0o644); err != nil {
		t.Fatalf("write kodepos: %v", err)
	}

	if _, err := Extract(Config{
		WilayahPath: wilayahPath,
		KodePosPath: kodePosPath,
		OutputDir:   outDir,
	}); err == nil {
		t.Fatal("expected error for invalid kode_wilayah, got nil")
	}
}
