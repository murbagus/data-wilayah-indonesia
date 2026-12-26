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
	countriesPath := filepath.Join(tmp, "countries.csv")
	statesPath := filepath.Join(tmp, "states.csv")
	countiesPath := filepath.Join(tmp, "counties.csv")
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

	countriesContent := strings.Join([]string{
		"id,name,iso3,iso2,numeric_code,phonecode,currency,currency_name,currency_symbol,region,region_id,emoji,emojiU",
		`102,Indonesia,IDN,ID,360,62,IDR,"Indonesian rupiah",Rp,Asia,3,🇮🇩,"U+1F1EE U+1F1E9"`,
		`14,Australia,AUS,AU,036,61,AUD,"Australian dollar",$,Oceania,5,🇦🇺,"U+1F1E6 U+1F1FA"`,
		`30,"Bouvet Island",BVT,BV,074,55,NOK,"Norwegian krone",kr,,,🇧🇻,"U+1F1E7 U+1F1FB"`,
		`165,Norway,NOR,NO,578,47,NOK,"Norwegian krone",kr,Europe,4,🇳🇴,"U+1F1F3 U+1F1F4"`,
	}, "\n") + "\n"

	statesContent := strings.Join([]string{
		"id,name,country_id,country_code,level,parent_id",
		`1822,Aceh,102,ID,1,`,
		`3909,"New South Wales",14,AU,1,`,
		`3910,Victoria,14,AU,1,NULL`,
		`9999,"Sub District",14,AU,2,3909`,
	}, "\n") + "\n"

	countiesContent := strings.Join([]string{
		"id,name,state_id,country_id,parent_id",
		`8367,"Kabupaten Aceh Selatan",1822,102,`,
		`9001,Sydney,3909,14,`,
		`9002,Melbourne,3910,14,NULL`,
		`9003,"Sub County",3909,14,9001`,
		`9004,"No State County",,14,`,
		`9005,"Orphan Sub-State County",9999,14,`,
	}, "\n") + "\n"

	for path, content := range map[string]string{
		wilayahPath:   wilayahContent,
		kodePosPath:   kodePosContent,
		countriesPath: countriesContent,
		statesPath:    statesContent,
		countiesPath:  countiesContent,
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	stats, err := Extract(Config{
		WilayahPath:   wilayahPath,
		KodePosPath:   kodePosPath,
		CountriesPath: countriesPath,
		StatesPath:    statesPath,
		CountiesPath:  countiesPath,
		OutputDir:     outDir,
	})
	if err != nil {
		t.Fatalf("Extract() error: %v", err)
	}

	if stats.Benua != 3 || stats.MataUang != 3 || stats.Negara != 4 {
		t.Errorf("unexpected global stats: %+v", stats)
	}
	if stats.ProvinsiLuar != 3 || stats.ProvinsiLuarSkipped != 1 {
		t.Errorf("unexpected provinsi_luar stats: got=(%d, skipped %d), want=(3, skipped 1)", stats.ProvinsiLuar, stats.ProvinsiLuarSkipped)
	}
	if stats.KotaLuar != 3 || stats.KotaLuarSkippedParent != 1 || stats.KotaLuarSkippedNoState != 2 {
		t.Errorf("unexpected kota_luar stats: got=(%d, skipParent=%d, skipNoState=%d), want=(3, 1, 2)", stats.KotaLuar, stats.KotaLuarSkippedParent, stats.KotaLuarSkippedNoState)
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
			file: fileBenua,
			want: [][]string{
				{"id_benua", "benua"},
				{"3", "Asia"},
				{"4", "Europe"},
				{"5", "Oceania"},
			},
		},
		{
			file: fileMataUang,
			want: [][]string{
				{"id", "mata_uang", "nama_mata_uang", "simbol_mata_uang"},
				{"1", "AUD", "Australian dollar", "$"},
				{"2", "IDR", "Indonesian rupiah", "Rp"},
				{"3", "NOK", "Norwegian krone", "kr"},
			},
		},
		{
			file: fileNegara,
			want: [][]string{
				{"id", "id_benua", "id_mata_uang", "nama", "iso3", "iso2", "numeric_code", "kode_telepon", "emoji", "emojiU"},
				{"102", "3", "2", "Indonesia", "IDN", "ID", "360", "62", "🇮🇩", "U+1F1EE U+1F1E9"},
				{"14", "5", "1", "Australia", "AUS", "AU", "036", "61", "🇦🇺", "U+1F1E6 U+1F1FA"},
				{"30", "", "3", "Bouvet Island", "BVT", "BV", "074", "55", "🇧🇻", "U+1F1E7 U+1F1FB"},
				{"165", "4", "3", "Norway", "NOR", "NO", "578", "47", "🇳🇴", "U+1F1F3 U+1F1F4"},
			},
		},
		{
			file: fileProvinsiLuar,
			want: [][]string{
				{"id", "nama", "id_negara"},
				{"1822", "Aceh", "102"},
				{"3909", "New South Wales", "14"},
				{"3910", "Victoria", "14"},
			},
		},
		{
			file: fileKotaLuar,
			want: [][]string{
				{"id", "nama", "id_provinsi"},
				{"8367", "Kabupaten Aceh Selatan", "1822"},
				{"9001", "Sydney", "3909"},
				{"9002", "Melbourne", "3910"},
			},
		},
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
