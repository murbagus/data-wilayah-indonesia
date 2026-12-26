package main

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	ioBufferSize      = 256 * 1024
	initialKodePosCap = 85000
	fileBenua         = "benua.csv"
	fileMataUang      = "mata_uang.csv"
	fileNegara        = "negara.csv"
	fileProvinsi      = "provinsi.csv"
	fileProvinsiLuar  = "provinsi_luar.csv"
	fileKabupatenKota = "kabupaten_kota.csv"
	fileKotaLuar      = "kota_luar.csv"
	fileKecamatan     = "kecamatan.csv"
	fileDesaKelurahan = "desa_kelurahan.csv"
)

// Config holds input and output paths for extraction.
type Config struct {
	WilayahPath   string
	KodePosPath   string
	CountriesPath string
	StatesPath    string
	CountiesPath  string
	OutputDir     string
}

// Stats summarizes extracted counts and execution duration.
type Stats struct {
	Benua                  int
	MataUang               int
	Negara                 int
	Provinsi               int
	ProvinsiLuar           int
	ProvinsiLuarSkipped    int
	KabupatenKota          int
	KotaLuar               int
	KotaLuarSkippedParent  int
	KotaLuarSkippedNoState int
	Kecamatan              int
	DesaKelurahan          int
	KodePosLoaded          int
	KodePosSkipped         int
	MissingKodePos         int
	Duration               time.Duration
}

type csvOutput struct {
	file   *os.File
	buf    *bufio.Writer
	writer *csv.Writer
	closed bool
}

func newCSVOutput(path string, header []string) (*csvOutput, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, fmt.Errorf("buat file %s: %w", path, err)
	}
	bw := bufio.NewWriterSize(f, ioBufferSize)
	cw := csv.NewWriter(bw)
	if err := cw.Write(header); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("tulis header %s: %w", path, err)
	}
	return &csvOutput{
		file:   f,
		buf:    bw,
		writer: cw,
	}, nil
}

func (o *csvOutput) Write(record []string) error {
	return o.writer.Write(record)
}

func (o *csvOutput) Close() error {
	if o == nil || o.closed {
		return nil
	}
	o.closed = true

	o.writer.Flush()
	csvErr := o.writer.Error()
	bufErr := o.buf.Flush()
	fileErr := o.file.Close()

	return errors.Join(csvErr, bufErr, fileErr)
}

func stripUTF8BOM(r *bufio.Reader) error {
	prefix, err := r.Peek(3)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
		return err
	}
	if len(prefix) == 3 && prefix[0] == 0xef && prefix[1] == 0xbb && prefix[2] == 0xbf {
		_, err = r.Discard(3)
		return err
	}
	return nil
}

func indexCSVHeader(header []string, required []string, path string) (map[string]int, error) {
	idx := make(map[string]int, len(header))
	for i, col := range header {
		idx[strings.TrimSpace(col)] = i
	}
	for _, req := range required {
		if _, ok := idx[req]; !ok {
			return nil, fmt.Errorf("kolom %q tidak ditemukan pada header %s", req, path)
		}
	}
	return idx, nil
}

func isDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isFiveDigits(s string) bool {
	if len(s) != 5 {
		return false
	}
	return isDigit(s[0]) && isDigit(s[1]) && isDigit(s[2]) && isDigit(s[3]) && isDigit(s[4])
}

// classifyCode validates an administrative area code strictly against Kepmendagri formats:
// Level 1: xx (2), Level 2: xx.xx (5), Level 3: xx.xx.xx (8), Level 4: xx.xx.xx.xxxx (13).
// Returns 0 for invalid codes.
func classifyCode(code string) int {
	switch len(code) {
	case 2:
		if isDigit(code[0]) && isDigit(code[1]) {
			return 1
		}
	case 5:
		if isDigit(code[0]) && isDigit(code[1]) &&
			code[2] == '.' &&
			isDigit(code[3]) && isDigit(code[4]) {
			return 2
		}
	case 8:
		if isDigit(code[0]) && isDigit(code[1]) &&
			code[2] == '.' &&
			isDigit(code[3]) && isDigit(code[4]) &&
			code[5] == '.' &&
			isDigit(code[6]) && isDigit(code[7]) {
			return 3
		}
	case 13:
		if isDigit(code[0]) && isDigit(code[1]) &&
			code[2] == '.' &&
			isDigit(code[3]) && isDigit(code[4]) &&
			code[5] == '.' &&
			isDigit(code[6]) && isDigit(code[7]) &&
			code[8] == '.' &&
			isDigit(code[9]) && isDigit(code[10]) && isDigit(code[11]) && isDigit(code[12]) {
			return 4
		}
	}
	return 0
}

func loadKodePos(path string) (map[string]string, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, fmt.Errorf("buka file kode pos %s: %w", path, err)
	}
	defer f.Close()

	br := bufio.NewReaderSize(f, ioBufferSize)
	if err := stripUTF8BOM(br); err != nil {
		return nil, 0, fmt.Errorf("baca BOM file kode pos %s: %w", path, err)
	}

	r := csv.NewReader(br)
	r.TrimLeadingSpace = true
	r.FieldsPerRecord = -1
	r.ReuseRecord = true

	// Lewati baris header.
	if _, err := r.Read(); err != nil {
		if errors.Is(err, io.EOF) {
			return make(map[string]string), 0, nil
		}
		return nil, 0, fmt.Errorf("baca header kode pos %s: %w", path, err)
	}

	kodePosMap := make(map[string]string, initialKodePosCap)
	skipped := 0

	for {
		record, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, 0, fmt.Errorf("baca baris kode pos %s: %w", path, err)
		}

		if len(record) < 2 {
			skipped++
			continue
		}

		kode := strings.TrimSpace(record[0])
		kodePos := strings.TrimSpace(record[1])
		if classifyCode(kode) == 4 && isFiveDigits(kodePos) {
			kodePosMap[kode] = kodePos
		} else {
			skipped++
		}
	}

	return kodePosMap, skipped, nil
}

type benuaRecord struct {
	idBenua string
	benua   string
}

type mataUangRecord struct {
	kode   string
	nama   string
	simbol string
}

type negaraRecord struct {
	id          string
	idBenua     string
	kodeUang    string
	nama        string
	iso3        string
	iso2        string
	numericCode string
	kodeTelepon string
	emoji       string
	emojiU      string
}

func extractCountries(countriesPath, outputDir string) (int, int, int, error) {
	f, err := os.Open(countriesPath)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("buka file countries %s: %w", countriesPath, err)
	}
	defer f.Close()

	br := bufio.NewReaderSize(f, ioBufferSize)
	if err := stripUTF8BOM(br); err != nil {
		return 0, 0, 0, fmt.Errorf("baca BOM file countries %s: %w", countriesPath, err)
	}

	r := csv.NewReader(br)
	header, err := r.Read()
	if err != nil {
		return 0, 0, 0, fmt.Errorf("baca header countries %s: %w", countriesPath, err)
	}

	requiredCols := []string{
		"id", "name", "iso3", "iso2", "numeric_code", "phonecode",
		"currency", "currency_name", "currency_symbol",
		"region", "region_id", "emoji", "emojiU",
	}
	col, err := indexCSVHeader(header, requiredCols, countriesPath)
	if err != nil {
		return 0, 0, 0, err
	}

	benuaMap := make(map[string]string)
	mataUangMap := make(map[string]mataUangRecord)
	negaraList := make([]negaraRecord, 0, 260)

	lineNum := 1
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		lineNum++
		if err != nil {
			return 0, 0, 0, fmt.Errorf("baca baris %d pada %s: %w", lineNum, countriesPath, err)
		}

		id := strings.TrimSpace(rec[col["id"]])
		nama := strings.TrimSpace(rec[col["name"]])
		iso3 := strings.TrimSpace(rec[col["iso3"]])
		iso2 := strings.TrimSpace(rec[col["iso2"]])
		numericCode := strings.TrimSpace(rec[col["numeric_code"]])
		kodeTelepon := strings.TrimSpace(rec[col["phonecode"]])
		kodeUang := strings.TrimSpace(rec[col["currency"]])
		namaUang := strings.TrimSpace(rec[col["currency_name"]])
		simbolUang := strings.TrimSpace(rec[col["currency_symbol"]])
		benua := strings.TrimSpace(rec[col["region"]])
		idBenua := strings.TrimSpace(rec[col["region_id"]])
		emoji := strings.TrimSpace(rec[col["emoji"]])
		emojiU := strings.TrimSpace(rec[col["emojiU"]])

		if id == "" || nama == "" {
			return 0, 0, 0, fmt.Errorf("baris %d pada %s memiliki id atau name kosong", lineNum, countriesPath)
		}

		if idBenua != "" || benua != "" {
			if idBenua == "" || benua == "" {
				return 0, 0, 0, fmt.Errorf("baris %d pada %s memiliki region/region_id tidak lengkap (%q / %q)", lineNum, countriesPath, idBenua, benua)
			}
			if existing, ok := benuaMap[idBenua]; ok && existing != benua {
				return 0, 0, 0, fmt.Errorf("konflik benua untuk region_id %q pada baris %d: %q vs %q", idBenua, lineNum, existing, benua)
			}
			benuaMap[idBenua] = benua
		}

		if kodeUang == "" {
			return 0, 0, 0, fmt.Errorf("baris %d pada %s memiliki currency kosong", lineNum, countriesPath)
		}
		if existing, ok := mataUangMap[kodeUang]; ok {
			if existing.nama != namaUang || existing.simbol != simbolUang {
				return 0, 0, 0, fmt.Errorf("konflik data mata uang untuk %q pada baris %d: (%q, %q) vs (%q, %q)", kodeUang, lineNum, existing.nama, existing.simbol, namaUang, simbolUang)
			}
		} else {
			mataUangMap[kodeUang] = mataUangRecord{
				kode:   kodeUang,
				nama:   namaUang,
				simbol: simbolUang,
			}
		}

		negaraList = append(negaraList, negaraRecord{
			id:          id,
			idBenua:     idBenua,
			kodeUang:    kodeUang,
			nama:        nama,
			iso3:        iso3,
			iso2:        iso2,
			numericCode: numericCode,
			kodeTelepon: kodeTelepon,
			emoji:       emoji,
			emojiU:      emojiU,
		})
	}

	// Urutkan benua berdasarkan id_benua numerik (fallback string).
	benuaList := make([]benuaRecord, 0, len(benuaMap))
	for id, nama := range benuaMap {
		benuaList = append(benuaList, benuaRecord{idBenua: id, benua: nama})
	}
	sort.Slice(benuaList, func(i, j int) bool {
		ai, erri := strconv.Atoi(benuaList[i].idBenua)
		aj, errj := strconv.Atoi(benuaList[j].idBenua)
		if erri == nil && errj == nil {
			return ai < aj
		}
		return benuaList[i].idBenua < benuaList[j].idBenua
	})

	benuaOut, err := newCSVOutput(filepath.Join(outputDir, fileBenua), []string{"id_benua", "benua"})
	if err != nil {
		return 0, 0, 0, err
	}
	defer benuaOut.Close()

	for _, b := range benuaList {
		if err := benuaOut.Write([]string{b.idBenua, b.benua}); err != nil {
			return 0, 0, 0, fmt.Errorf("tulis %s: %w", fileBenua, err)
		}
	}

	// Urutkan mata uang berdasarkan kode mata_uang alfabetis agar deterministik.
	mataUangList := make([]mataUangRecord, 0, len(mataUangMap))
	for _, m := range mataUangMap {
		mataUangList = append(mataUangList, m)
	}
	sort.Slice(mataUangList, func(i, j int) bool {
		return mataUangList[i].kode < mataUangList[j].kode
	})

	mataUangOut, err := newCSVOutput(
		filepath.Join(outputDir, fileMataUang),
		[]string{"id", "mata_uang", "nama_mata_uang", "simbol_mata_uang"},
	)
	if err != nil {
		return 0, 0, 0, err
	}
	defer mataUangOut.Close()

	mataUangIDByCode := make(map[string]string, len(mataUangList))
	for i, m := range mataUangList {
		idStr := strconv.Itoa(i + 1)
		mataUangIDByCode[m.kode] = idStr
		if err := mataUangOut.Write([]string{idStr, m.kode, m.nama, m.simbol}); err != nil {
			return 0, 0, 0, fmt.Errorf("tulis %s: %w", fileMataUang, err)
		}
	}

	negaraOut, err := newCSVOutput(
		filepath.Join(outputDir, fileNegara),
		[]string{"id", "id_benua", "id_mata_uang", "nama", "iso3", "iso2", "numeric_code", "kode_telepon", "emoji", "emojiU"},
	)
	if err != nil {
		return 0, 0, 0, err
	}
	defer negaraOut.Close()

	for _, n := range negaraList {
		idMataUang := mataUangIDByCode[n.kodeUang]
		if err := negaraOut.Write([]string{
			n.id, n.idBenua, idMataUang, n.nama, n.iso3, n.iso2, n.numericCode, n.kodeTelepon, n.emoji, n.emojiU,
		}); err != nil {
			return 0, 0, 0, fmt.Errorf("tulis %s: %w", fileNegara, err)
		}
	}

	if err := errors.Join(benuaOut.Close(), mataUangOut.Close(), negaraOut.Close()); err != nil {
		return 0, 0, 0, fmt.Errorf("simpan output negara/benua/mata_uang: %w", err)
	}

	return len(benuaList), len(mataUangList), len(negaraList), nil
}

func isEmptyOrNull(s string) bool {
	v := strings.TrimSpace(s)
	return v == "" || strings.EqualFold(v, "null")
}

func extractStates(statesPath, outputDir string) (int, int, map[string]struct{}, error) {
	f, err := os.Open(statesPath)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("buka file states %s: %w", statesPath, err)
	}
	defer f.Close()

	br := bufio.NewReaderSize(f, ioBufferSize)
	if err := stripUTF8BOM(br); err != nil {
		return 0, 0, nil, fmt.Errorf("baca BOM file states %s: %w", statesPath, err)
	}

	r := csv.NewReader(br)
	header, err := r.Read()
	if err != nil {
		return 0, 0, nil, fmt.Errorf("baca header states %s: %w", statesPath, err)
	}

	col, err := indexCSVHeader(header, []string{"id", "name", "country_id", "parent_id"}, statesPath)
	if err != nil {
		return 0, 0, nil, err
	}

	out, err := newCSVOutput(filepath.Join(outputDir, fileProvinsiLuar), []string{"id", "nama", "id_negara"})
	if err != nil {
		return 0, 0, nil, err
	}
	defer out.Close()

	validStateIDs := make(map[string]struct{}, 4096)
	count := 0
	skipped := 0
	lineNum := 1
	row := make([]string, 3)

	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		lineNum++
		if err != nil {
			return 0, 0, nil, fmt.Errorf("baca baris %d pada %s: %w", lineNum, statesPath, err)
		}

		// Hanya ambil subdivisi top-level (setara provinsi/state, tanpa parent_id).
		if !isEmptyOrNull(rec[col["parent_id"]]) {
			skipped++
			continue
		}

		id := strings.TrimSpace(rec[col["id"]])
		nama := strings.TrimSpace(rec[col["name"]])
		idNegara := strings.TrimSpace(rec[col["country_id"]])
		if id == "" || nama == "" || idNegara == "" {
			return 0, 0, nil, fmt.Errorf("baris %d pada %s memiliki id/name/country_id kosong", lineNum, statesPath)
		}

		row[0], row[1], row[2] = id, nama, idNegara
		if err := out.Write(row); err != nil {
			return 0, 0, nil, fmt.Errorf("tulis baris %d ke %s: %w", lineNum, fileProvinsiLuar, err)
		}
		validStateIDs[id] = struct{}{}
		count++
	}

	if err := out.Close(); err != nil {
		return 0, 0, nil, fmt.Errorf("simpan %s: %w", fileProvinsiLuar, err)
	}

	return count, skipped, validStateIDs, nil
}

func extractCounties(countiesPath, outputDir string, validStateIDs map[string]struct{}) (int, int, int, error) {
	f, err := os.Open(countiesPath)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("buka file counties %s: %w", countiesPath, err)
	}
	defer f.Close()

	br := bufio.NewReaderSize(f, ioBufferSize)
	if err := stripUTF8BOM(br); err != nil {
		return 0, 0, 0, fmt.Errorf("baca BOM file counties %s: %w", countiesPath, err)
	}

	r := csv.NewReader(br)
	header, err := r.Read()
	if err != nil {
		return 0, 0, 0, fmt.Errorf("baca header counties %s: %w", countiesPath, err)
	}

	col, err := indexCSVHeader(header, []string{"id", "name", "state_id", "parent_id"}, countiesPath)
	if err != nil {
		return 0, 0, 0, err
	}

	out, err := newCSVOutput(filepath.Join(outputDir, fileKotaLuar), []string{"id", "nama", "id_provinsi"})
	if err != nil {
		return 0, 0, 0, err
	}
	defer out.Close()

	count := 0
	skippedParent := 0
	skippedNoState := 0
	lineNum := 1
	row := make([]string, 3)

	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		lineNum++
		if err != nil {
			return 0, 0, 0, fmt.Errorf("baca baris %d pada %s: %w", lineNum, countiesPath, err)
		}

		// Hanya ambil kabupaten/kota dengan parent_id kosong atau NULL.
		if !isEmptyOrNull(rec[col["parent_id"]]) {
			skippedParent++
			continue
		}

		id := strings.TrimSpace(rec[col["id"]])
		nama := strings.TrimSpace(rec[col["name"]])
		idProvinsi := strings.TrimSpace(rec[col["state_id"]])
		if id == "" || nama == "" {
			return 0, 0, 0, fmt.Errorf("baris %d pada %s memiliki id atau name kosong", lineNum, countiesPath)
		}

		// Pastikan state_id terisi dan berelasi valid dengan provinsi_luar.csv.
		if isEmptyOrNull(idProvinsi) {
			skippedNoState++
			continue
		}
		if validStateIDs != nil {
			if _, ok := validStateIDs[idProvinsi]; !ok {
				skippedNoState++
				continue
			}
		}

		row[0], row[1], row[2] = id, nama, idProvinsi
		if err := out.Write(row); err != nil {
			return 0, 0, 0, fmt.Errorf("tulis baris %d ke %s: %w", lineNum, fileKotaLuar, err)
		}
		count++
	}

	if err := out.Close(); err != nil {
		return 0, 0, 0, fmt.Errorf("simpan %s: %w", fileKotaLuar, err)
	}

	return count, skippedParent, skippedNoState, nil
}

// Extract splits source wilayah, kodepos, countries, and states CSVs into clean CSV files in cfg.OutputDir.
func Extract(cfg Config) (Stats, error) {
	start := time.Now()
	var stats Stats

	if err := os.MkdirAll(cfg.OutputDir, 0o755); err != nil {
		return stats, fmt.Errorf("buat folder output %s: %w", cfg.OutputDir, err)
	}

	if cfg.CountriesPath != "" {
		benuaCnt, mataUangCnt, negaraCnt, err := extractCountries(cfg.CountriesPath, cfg.OutputDir)
		if err != nil {
			return stats, err
		}
		stats.Benua = benuaCnt
		stats.MataUang = mataUangCnt
		stats.Negara = negaraCnt
	}

	var validStateIDs map[string]struct{}
	if cfg.StatesPath != "" {
		provLuarCnt, provLuarSkip, stateIDs, err := extractStates(cfg.StatesPath, cfg.OutputDir)
		if err != nil {
			return stats, err
		}
		stats.ProvinsiLuar = provLuarCnt
		stats.ProvinsiLuarSkipped = provLuarSkip
		validStateIDs = stateIDs
	}

	if cfg.CountiesPath != "" {
		kotaLuarCnt, skipParent, skipNoState, err := extractCounties(cfg.CountiesPath, cfg.OutputDir, validStateIDs)
		if err != nil {
			return stats, err
		}
		stats.KotaLuar = kotaLuarCnt
		stats.KotaLuarSkippedParent = skipParent
		stats.KotaLuarSkippedNoState = skipNoState
	}

	kodePosMap, skipped, err := loadKodePos(cfg.KodePosPath)
	if err != nil {
		return stats, err
	}
	stats.KodePosLoaded = len(kodePosMap)
	stats.KodePosSkipped = skipped

	headerBase := []string{"kode_wilayah", "nama"}
	headerDesa := []string{"kode_wilayah", "nama", "kode_pos"}

	provOut, err := newCSVOutput(filepath.Join(cfg.OutputDir, fileProvinsi), headerBase)
	if err != nil {
		return stats, err
	}
	defer provOut.Close()

	kabOut, err := newCSVOutput(filepath.Join(cfg.OutputDir, fileKabupatenKota), headerBase)
	if err != nil {
		return stats, err
	}
	defer kabOut.Close()

	kecOut, err := newCSVOutput(filepath.Join(cfg.OutputDir, fileKecamatan), headerBase)
	if err != nil {
		return stats, err
	}
	defer kecOut.Close()

	desaOut, err := newCSVOutput(filepath.Join(cfg.OutputDir, fileDesaKelurahan), headerDesa)
	if err != nil {
		return stats, err
	}
	defer desaOut.Close()

	wf, err := os.Open(cfg.WilayahPath)
	if err != nil {
		return stats, fmt.Errorf("buka file wilayah %s: %w", cfg.WilayahPath, err)
	}
	defer wf.Close()

	wbr := bufio.NewReaderSize(wf, ioBufferSize)
	if err := stripUTF8BOM(wbr); err != nil {
		return stats, fmt.Errorf("baca BOM file wilayah %s: %w", cfg.WilayahPath, err)
	}

	wr := csv.NewReader(wbr)
	wr.TrimLeadingSpace = true
	wr.ReuseRecord = true

	// Lewati baris header.
	if _, err := wr.Read(); err != nil && !errors.Is(err, io.EOF) {
		return stats, fmt.Errorf("baca header wilayah %s: %w", cfg.WilayahPath, err)
	}

	row2 := make([]string, 2)
	row3 := make([]string, 3)
	lineNum := 1

	for {
		record, err := wr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		lineNum++
		if err != nil {
			return stats, fmt.Errorf("baca baris %d pada %s: %w", lineNum, cfg.WilayahPath, err)
		}
		if len(record) != 2 {
			return stats, fmt.Errorf("baris %d pada %s memiliki %d kolom, diharapkan 2", lineNum, cfg.WilayahPath, len(record))
		}

		kode := strings.TrimSpace(record[0])
		nama := strings.TrimSpace(record[1])

		switch classifyCode(kode) {
		case 1:
			row2[0], row2[1] = kode, nama
			if err := provOut.Write(row2); err != nil {
				return stats, fmt.Errorf("tulis baris %d ke %s: %w", lineNum, fileProvinsi, err)
			}
			stats.Provinsi++
		case 2:
			row2[0], row2[1] = kode, nama
			if err := kabOut.Write(row2); err != nil {
				return stats, fmt.Errorf("tulis baris %d ke %s: %w", lineNum, fileKabupatenKota, err)
			}
			stats.KabupatenKota++
		case 3:
			row2[0], row2[1] = kode, nama
			if err := kecOut.Write(row2); err != nil {
				return stats, fmt.Errorf("tulis baris %d ke %s: %w", lineNum, fileKecamatan, err)
			}
			stats.Kecamatan++
		case 4:
			kp, ok := kodePosMap[kode]
			if !ok {
				stats.MissingKodePos++
			}
			row3[0], row3[1], row3[2] = kode, nama, kp
			if err := desaOut.Write(row3); err != nil {
				return stats, fmt.Errorf("tulis baris %d ke %s: %w", lineNum, fileDesaKelurahan, err)
			}
			stats.DesaKelurahan++
		default:
			return stats, fmt.Errorf("kode_wilayah tidak valid pada baris %d: %q", lineNum, kode)
		}
	}

	if err := errors.Join(provOut.Close(), kabOut.Close(), kecOut.Close(), desaOut.Close()); err != nil {
		return stats, fmt.Errorf("simpan file output: %w", err)
	}

	stats.Duration = time.Since(start)
	return stats, nil
}
