package main

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// IDType defines the primary key format for generated tables and CSVs.
type IDType string

const (
	IDTypeInt    IDType = "int"
	IDTypeUUIDv7 IDType = "uuidv7"
)

// SQLDialect defines the SQL dialect for generated DDL scripts.
type SQLDialect string

const (
	DialectPostgres SQLDialect = "postgres"
	DialectMySQL    SQLDialect = "mysql"
)

const (
	fileDDL      = "ddl.sql"
	fileMetadata = "metadata.txt"
)

// GenerateConfig holds options for generating DDL and ID-augmented CSV files.
type GenerateConfig struct {
	DataDir   string
	OutputDir string
	IDType    IDType
	Dialect   SQLDialect
	Now       func() time.Time
}

// IntTypeChoice describes the integer column type chosen for a table based on its row count.
type IntTypeChoice struct {
	SQLType string
	Reason  string
}

// ForeignKeySummary stores metadata for a single foreign key relationship.
type ForeignKeySummary struct {
	Column   string
	RefTable string
	SQLType  string
	Nullable bool
}

// TableSummary stores metadata for a single generated table.
type TableSummary struct {
	Name        string
	FileName    string
	Rows        int
	IDSQLType   string
	IDReason    string
	ForeignKeys []ForeignKeySummary
}

// GenerateStats summarizes the result of a generation run.
type GenerateStats struct {
	OutputDir   string
	GeneratedAt time.Time
	IDType      IDType
	Dialect     SQLDialect
	Tables      []TableSummary
	Duration    time.Duration
}

// ParseIDType validates and normalizes an ID type string.
func ParseIDType(raw string) (IDType, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "int", "integer", "bigint", "biginteger":
		return IDTypeInt, nil
	case "uuidv7", "uuid7", "uuid":
		return IDTypeUUIDv7, nil
	default:
		return "", fmt.Errorf("jenis ID tidak valid %q (gunakan 'int' atau 'uuidv7')", raw)
	}
}

// ParseSQLDialect validates and normalizes a SQL dialect string.
func ParseSQLDialect(raw string) (SQLDialect, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "postgres", "postgresql", "pg":
		return DialectPostgres, nil
	case "mysql", "mariadb":
		return DialectMySQL, nil
	default:
		return "", fmt.Errorf("dialek SQL tidak valid %q (gunakan 'postgres' atau 'mysql')", raw)
	}
}

// selectIntType chooses the smallest safe integer type for a table given its row count.
func selectIntType(dialect SQLDialect, rowCount int) IntTypeChoice {
	switch dialect {
	case DialectMySQL:
		switch {
		case rowCount <= 255:
			return IntTypeChoice{
				SQLType: "TINYINT UNSIGNED",
				Reason:  fmt.Sprintf("%d baris <= 255 (1 byte, maks 255)", rowCount),
			}
		case rowCount <= 65535:
			return IntTypeChoice{
				SQLType: "SMALLINT UNSIGNED",
				Reason:  fmt.Sprintf("%d baris <= 65.535 (2 byte, maks 65.535)", rowCount),
			}
		case rowCount <= 4294967295:
			return IntTypeChoice{
				SQLType: "INT UNSIGNED",
				Reason:  fmt.Sprintf("%d baris <= 4.294.967.295 (4 byte, maks ~4,29 miliar)", rowCount),
			}
		default:
			return IntTypeChoice{
				SQLType: "BIGINT UNSIGNED",
				Reason:  fmt.Sprintf("%d baris > 4.294.967.295 (8 byte)", rowCount),
			}
		}
	default: // PostgreSQL
		switch {
		case rowCount <= 32767:
			return IntTypeChoice{
				SQLType: "SMALLINT",
				Reason:  fmt.Sprintf("%d baris <= 32.767 (2 byte, maks 32.767)", rowCount),
			}
		case rowCount <= 2147483647:
			return IntTypeChoice{
				SQLType: "INTEGER",
				Reason:  fmt.Sprintf("%d baris <= 2.147.483.647 (4 byte, maks ~2,14 miliar)", rowCount),
			}
		default:
			return IntTypeChoice{
				SQLType: "BIGINT",
				Reason:  fmt.Sprintf("%d baris > 2.147.483.647 (8 byte)", rowCount),
			}
		}
	}
}

func createTimestampDir(baseDir string, now time.Time) (string, error) {
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return "", fmt.Errorf("buat folder dasar %s: %w", baseDir, err)
	}

	baseName := now.Format("20060102_150405")
	for i := 0; i < 100; i++ {
		name := baseName
		if i > 0 {
			name = fmt.Sprintf("%s_%02d", baseName, i)
		}
		candidate := filepath.Join(baseDir, name)
		err := os.Mkdir(candidate, 0o755)
		if err == nil {
			return candidate, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("buat folder output %s: %w", candidate, err)
		}
	}
	return "", fmt.Errorf("gagal membuat folder timestamp unik di %s", baseDir)
}

type idProducer struct {
	idType IDType
	uuid   *uuidV7Generator
	seq    int64
}

func newIDProducer(idType IDType) *idProducer {
	p := &idProducer{idType: idType}
	if idType == IDTypeUUIDv7 {
		p.uuid = newUUIDv7Generator()
	}
	return p
}

func (p *idProducer) ResetSequence() {
	p.seq = 0
}

func (p *idProducer) Next() (string, error) {
	if p.idType == IDTypeUUIDv7 {
		return p.uuid.Next()
	}
	p.seq++
	return strconv.FormatInt(p.seq, 10), nil
}

type levelJob struct {
	tableName   string
	fileName    string
	level       int
	expectedIn  int
	parentSlice int // prefix length in kode_wilayah to locate parent
	fkColumn    string
	fkTable     string
	hasKodePos  bool
}

// Generate reads CSV files from cfg.DataDir and writes DDL, ID-augmented CSVs, and metadata.txt
// into a timestamped directory under cfg.OutputDir.
func Generate(cfg GenerateConfig) (GenerateStats, error) {
	start := time.Now()
	var stats GenerateStats

	idType, err := ParseIDType(string(cfg.IDType))
	if err != nil {
		return stats, err
	}
	dialect, err := ParseSQLDialect(string(cfg.Dialect))
	if err != nil {
		return stats, err
	}
	if cfg.DataDir == "" {
		cfg.DataDir = "data"
	}
	if cfg.OutputDir == "" {
		cfg.OutputDir = "generate"
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	generatedAt := nowFn()
	runDir, err := createTimestampDir(cfg.OutputDir, generatedAt)
	if err != nil {
		return stats, err
	}

	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(runDir)
		}
	}()

	producer := newIDProducer(idType)
	summaries := make([]TableSummary, 0, 7)

	// 1. Benua
	producer.ResetSequence()
	benuaCount, benuaIDs, err := processBenuaCSV(
		filepath.Join(cfg.DataDir, fileBenua),
		filepath.Join(runDir, fileBenua),
		producer,
	)
	if err != nil {
		return stats, err
	}
	summaries = append(summaries, TableSummary{
		Name:     "benua",
		FileName: fileBenua,
		Rows:     benuaCount,
	})

	// 2. Mata Uang
	producer.ResetSequence()
	mataUangCount, mataUangIDs, err := processMataUangCSV(
		filepath.Join(cfg.DataDir, fileMataUang),
		filepath.Join(runDir, fileMataUang),
		producer,
	)
	if err != nil {
		return stats, err
	}
	summaries = append(summaries, TableSummary{
		Name:     "mata_uang",
		FileName: fileMataUang,
		Rows:     mataUangCount,
	})

	// 3. Negara (berelasi dengan benua & mata_uang)
	producer.ResetSequence()
	negaraCount, negaraIDs, indonesiaSourceID, indonesiaGenID, err := processNegaraCSV(
		filepath.Join(cfg.DataDir, fileNegara),
		filepath.Join(runDir, fileNegara),
		producer,
		benuaIDs,
		mataUangIDs,
	)
	if err != nil {
		return stats, err
	}
	summaries = append(summaries, TableSummary{
		Name:     "negara",
		FileName: fileNegara,
		Rows:     negaraCount,
		ForeignKeys: []ForeignKeySummary{
			{Column: "benua_id", RefTable: "benua", Nullable: true},
			{Column: "mata_uang_id", RefTable: "mata_uang", Nullable: false},
		},
	})

	// 4. Provinsi (gabungan data/provinsi.csv Indonesia + data/provinsi_luar.csv non-Indonesia)
	producer.ResetSequence()
	provCount, provIDsByKode, provLuarGenIDs, indoProvSourceIDs, err := processProvinsiMergedCSV(
		filepath.Join(cfg.DataDir, fileProvinsi),
		filepath.Join(cfg.DataDir, fileProvinsiLuar),
		filepath.Join(runDir, fileProvinsi),
		producer,
		negaraIDs,
		indonesiaSourceID,
		indonesiaGenID,
	)
	if err != nil {
		return stats, err
	}
	summaries = append(summaries, TableSummary{
		Name:     "provinsi",
		FileName: fileProvinsi,
		Rows:     provCount,
		ForeignKeys: []ForeignKeySummary{
			{Column: "negara_id", RefTable: "negara", Nullable: false},
		},
	})

	// 5. Kabupaten/Kota (gabungan data/kabupaten_kota.csv Indonesia + data/kota_luar.csv non-Indonesia)
	producer.ResetSequence()
	kabCount, kabIDsByKode, err := processKabupatenKotaMergedCSV(
		filepath.Join(cfg.DataDir, fileKabupatenKota),
		filepath.Join(cfg.DataDir, fileKotaLuar),
		filepath.Join(runDir, fileKabupatenKota),
		producer,
		provIDsByKode,
		provLuarGenIDs,
		indoProvSourceIDs,
	)
	if err != nil {
		return stats, err
	}
	summaries = append(summaries, TableSummary{
		Name:     "kabupaten_kota",
		FileName: fileKabupatenKota,
		Rows:     kabCount,
		ForeignKeys: []ForeignKeySummary{
			{Column: "provinsi_id", RefTable: "provinsi", Nullable: false},
		},
	})

	// 6-7. Wilayah administrasi Indonesia level 3-4 (kecamatan, desa_kelurahan)
	wilayahJobs := []levelJob{
		{
			tableName:   "kecamatan",
			fileName:    fileKecamatan,
			level:       3,
			expectedIn:  2,
			parentSlice: 5,
			fkColumn:    "kabupaten_kota_id",
			fkTable:     "kabupaten_kota",
		},
		{
			tableName:   "desa_kelurahan",
			fileName:    fileDesaKelurahan,
			level:       4,
			expectedIn:  3,
			parentSlice: 8,
			fkColumn:    "kecamatan_id",
			fkTable:     "kecamatan",
			hasKodePos:  true,
		},
	}

	parentIDs := kabIDsByKode
	for idx, job := range wilayahJobs {
		producer.ResetSequence()
		retainForChildren := idx < len(wilayahJobs)-1

		count, currentIDs, err := processWilayahTableCSV(
			filepath.Join(cfg.DataDir, job.fileName),
			filepath.Join(runDir, job.fileName),
			job,
			producer,
			parentIDs,
			retainForChildren,
		)
		if err != nil {
			return stats, err
		}
		parentIDs = currentIDs

		summaries = append(summaries, TableSummary{
			Name:     job.tableName,
			FileName: job.fileName,
			Rows:     count,
			ForeignKeys: []ForeignKeySummary{
				{Column: job.fkColumn, RefTable: job.fkTable, Nullable: false},
			},
		})
	}

	assignColumnTypes(summaries, idType, dialect)

	stats = GenerateStats{
		OutputDir:   runDir,
		GeneratedAt: generatedAt,
		IDType:      idType,
		Dialect:     dialect,
		Tables:      summaries,
	}

	if err := writeDDL(filepath.Join(runDir, fileDDL), stats); err != nil {
		return stats, err
	}
	stats.Duration = time.Since(start)
	if err := writeMetadata(filepath.Join(runDir, fileMetadata), stats); err != nil {
		return stats, err
	}

	success = true
	return stats, nil
}

func openCSVReader(path string) (*os.File, *csv.Reader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, fmt.Errorf("buka %s: %w", path, err)
	}
	br := bufio.NewReaderSize(f, ioBufferSize)
	if err := stripUTF8BOM(br); err != nil {
		_ = f.Close()
		return nil, nil, fmt.Errorf("baca BOM %s: %w", path, err)
	}
	r := csv.NewReader(br)
	r.TrimLeadingSpace = true
	return f, r, nil
}

func processBenuaCSV(inPath, outPath string, producer *idProducer) (int, map[string]string, error) {
	inFile, r, err := openCSVReader(inPath)
	if err != nil {
		return 0, nil, err
	}
	defer inFile.Close()

	header, err := r.Read()
	if err != nil {
		return 0, nil, fmt.Errorf("baca header %s: %w", inPath, err)
	}
	col, err := indexCSVHeader(header, []string{"id_benua", "benua"}, inPath)
	if err != nil {
		return 0, nil, err
	}

	out, err := newCSVOutput(outPath, []string{"id", "benua"})
	if err != nil {
		return 0, nil, err
	}
	defer out.Close()

	idMap := make(map[string]string, 8)
	count := 0
	lineNum := 1

	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		lineNum++
		if err != nil {
			return 0, nil, fmt.Errorf("baca baris %d pada %s: %w", lineNum, inPath, err)
		}

		srcID := strings.TrimSpace(rec[col["id_benua"]])
		benua := strings.TrimSpace(rec[col["benua"]])
		if srcID == "" || benua == "" {
			return 0, nil, fmt.Errorf("baris %d pada %s memiliki id_benua atau benua kosong", lineNum, inPath)
		}

		id, err := producer.Next()
		if err != nil {
			return 0, nil, err
		}
		if err := out.Write([]string{id, benua}); err != nil {
			return 0, nil, fmt.Errorf("tulis baris %d ke %s: %w", lineNum, outPath, err)
		}
		idMap[srcID] = id
		count++
	}

	if err := out.Close(); err != nil {
		return 0, nil, fmt.Errorf("simpan %s: %w", outPath, err)
	}
	return count, idMap, nil
}

func processMataUangCSV(inPath, outPath string, producer *idProducer) (int, map[string]string, error) {
	inFile, r, err := openCSVReader(inPath)
	if err != nil {
		return 0, nil, err
	}
	defer inFile.Close()

	header, err := r.Read()
	if err != nil {
		return 0, nil, fmt.Errorf("baca header %s: %w", inPath, err)
	}
	col, err := indexCSVHeader(header, []string{"id", "mata_uang", "nama_mata_uang", "simbol_mata_uang"}, inPath)
	if err != nil {
		return 0, nil, err
	}

	out, err := newCSVOutput(outPath, []string{"id", "mata_uang", "nama_mata_uang", "simbol_mata_uang"})
	if err != nil {
		return 0, nil, err
	}
	defer out.Close()

	idMap := make(map[string]string, 160)
	count := 0
	lineNum := 1

	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		lineNum++
		if err != nil {
			return 0, nil, fmt.Errorf("baca baris %d pada %s: %w", lineNum, inPath, err)
		}

		srcID := strings.TrimSpace(rec[col["id"]])
		kode := strings.TrimSpace(rec[col["mata_uang"]])
		nama := strings.TrimSpace(rec[col["nama_mata_uang"]])
		simbol := strings.TrimSpace(rec[col["simbol_mata_uang"]])
		if srcID == "" || kode == "" {
			return 0, nil, fmt.Errorf("baris %d pada %s memiliki id atau mata_uang kosong", lineNum, inPath)
		}

		id, err := producer.Next()
		if err != nil {
			return 0, nil, err
		}
		if err := out.Write([]string{id, kode, nama, simbol}); err != nil {
			return 0, nil, fmt.Errorf("tulis baris %d ke %s: %w", lineNum, outPath, err)
		}
		idMap[srcID] = id
		count++
	}

	if err := out.Close(); err != nil {
		return 0, nil, fmt.Errorf("simpan %s: %w", outPath, err)
	}
	return count, idMap, nil
}

func processNegaraCSV(
	inPath string,
	outPath string,
	producer *idProducer,
	benuaIDs map[string]string,
	mataUangIDs map[string]string,
) (int, map[string]string, string, string, error) {
	inFile, r, err := openCSVReader(inPath)
	if err != nil {
		return 0, nil, "", "", err
	}
	defer inFile.Close()

	header, err := r.Read()
	if err != nil {
		return 0, nil, "", "", fmt.Errorf("baca header %s: %w", inPath, err)
	}
	col, err := indexCSVHeader(header, []string{
		"id", "id_benua", "id_mata_uang", "nama", "iso3", "iso2", "numeric_code", "kode_telepon", "emoji", "emojiU",
	}, inPath)
	if err != nil {
		return 0, nil, "", "", err
	}

	out, err := newCSVOutput(outPath, []string{
		"id", "benua_id", "mata_uang_id", "nama", "iso3", "iso2", "numeric_code", "kode_telepon", "emoji", "emojiU",
	})
	if err != nil {
		return 0, nil, "", "", err
	}
	defer out.Close()

	idMap := make(map[string]string, 260)
	var indonesiaSourceID, indonesiaGenID string
	count := 0
	lineNum := 1

	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		lineNum++
		if err != nil {
			return 0, nil, "", "", fmt.Errorf("baca baris %d pada %s: %w", lineNum, inPath, err)
		}

		srcID := strings.TrimSpace(rec[col["id"]])
		srcBenuaID := strings.TrimSpace(rec[col["id_benua"]])
		srcMataUangID := strings.TrimSpace(rec[col["id_mata_uang"]])
		nama := strings.TrimSpace(rec[col["nama"]])
		iso3 := strings.TrimSpace(rec[col["iso3"]])
		iso2 := strings.TrimSpace(rec[col["iso2"]])
		numericCode := strings.TrimSpace(rec[col["numeric_code"]])
		kodeTelepon := strings.TrimSpace(rec[col["kode_telepon"]])
		emoji := strings.TrimSpace(rec[col["emoji"]])
		emojiU := strings.TrimSpace(rec[col["emojiU"]])

		if srcID == "" || nama == "" {
			return 0, nil, "", "", fmt.Errorf("baris %d pada %s memiliki id atau nama kosong", lineNum, inPath)
		}

		benuaGenID := ""
		if srcBenuaID != "" {
			var ok bool
			benuaGenID, ok = benuaIDs[srcBenuaID]
			if !ok {
				return 0, nil, "", "", fmt.Errorf("benua (%q) tidak ditemukan untuk negara %q pada baris %d", srcBenuaID, nama, lineNum)
			}
		}

		mataUangGenID, ok := mataUangIDs[srcMataUangID]
		if !ok {
			return 0, nil, "", "", fmt.Errorf("mata_uang (%q) tidak ditemukan untuk negara %q pada baris %d", srcMataUangID, nama, lineNum)
		}

		id, err := producer.Next()
		if err != nil {
			return 0, nil, "", "", err
		}
		if err := out.Write([]string{
			id, benuaGenID, mataUangGenID, nama, iso3, iso2, numericCode, kodeTelepon, emoji, emojiU,
		}); err != nil {
			return 0, nil, "", "", fmt.Errorf("tulis baris %d ke %s: %w", lineNum, outPath, err)
		}

		idMap[srcID] = id
		if strings.EqualFold(iso2, "ID") {
			indonesiaSourceID = srcID
			indonesiaGenID = id
		}
		count++
	}

	if err := out.Close(); err != nil {
		return 0, nil, "", "", fmt.Errorf("simpan %s: %w", outPath, err)
	}
	if indonesiaGenID == "" {
		return 0, nil, "", "", fmt.Errorf("negara Indonesia (iso2=ID) tidak ditemukan pada %s", inPath)
	}
	return count, idMap, indonesiaSourceID, indonesiaGenID, nil
}

func processProvinsiMergedCSV(
	indoPath string,
	luarPath string,
	outPath string,
	producer *idProducer,
	negaraIDs map[string]string,
	indonesiaSourceID string,
	indonesiaGenID string,
) (int, map[string]string, map[string]string, map[string]struct{}, error) {
	out, err := newCSVOutput(outPath, []string{"id", "negara_id", "kode_wilayah", "nama"})
	if err != nil {
		return 0, nil, nil, nil, err
	}
	defer out.Close()

	provIDsByKode := make(map[string]string, 64)
	provLuarGenIDs := make(map[string]string, 4096)
	indoProvSourceIDs := make(map[string]struct{}, 64)
	count := 0

	// Bagian 1: Provinsi Indonesia dari data/provinsi.csv (memiliki kode_wilayah 2 digit)
	{
		inFile, r, err := openCSVReader(indoPath)
		if err != nil {
			return 0, nil, nil, nil, err
		}
		defer inFile.Close()
		r.ReuseRecord = true

		if _, err := r.Read(); err != nil && !errors.Is(err, io.EOF) {
			return 0, nil, nil, nil, fmt.Errorf("baca header %s: %w", indoPath, err)
		}

		outRow := make([]string, 4)
		lineNum := 1
		for {
			rec, err := r.Read()
			if errors.Is(err, io.EOF) {
				break
			}
			lineNum++
			if err != nil {
				return 0, nil, nil, nil, fmt.Errorf("baca baris %d pada %s: %w", lineNum, indoPath, err)
			}
			if len(rec) != 2 {
				return 0, nil, nil, nil, fmt.Errorf("baris %d pada %s memiliki %d kolom, diharapkan 2", lineNum, indoPath, len(rec))
			}

			kode := strings.TrimSpace(rec[0])
			nama := strings.TrimSpace(rec[1])
			if classifyCode(kode) != 1 {
				return 0, nil, nil, nil, fmt.Errorf("kode_wilayah tidak valid untuk provinsi pada baris %d: %q", lineNum, kode)
			}

			id, err := producer.Next()
			if err != nil {
				return 0, nil, nil, nil, err
			}

			outRow[0], outRow[1], outRow[2], outRow[3] = id, indonesiaGenID, kode, nama
			if err := out.Write(outRow); err != nil {
				return 0, nil, nil, nil, fmt.Errorf("tulis baris %d ke %s: %w", lineNum, outPath, err)
			}
			provIDsByKode[kode] = id
			count++
		}
	}

	// Bagian 2: Provinsi luar negeri dari data/provinsi_luar.csv (kecuali Indonesia; kode_wilayah NULL / kosong)
	{
		inFile, r, err := openCSVReader(luarPath)
		if err != nil {
			return 0, nil, nil, nil, err
		}
		defer inFile.Close()

		header, err := r.Read()
		if err != nil {
			return 0, nil, nil, nil, fmt.Errorf("baca header %s: %w", luarPath, err)
		}
		col, err := indexCSVHeader(header, []string{"id", "nama", "id_negara"}, luarPath)
		if err != nil {
			return 0, nil, nil, nil, err
		}

		outRow := make([]string, 4)
		lineNum := 1
		for {
			rec, err := r.Read()
			if errors.Is(err, io.EOF) {
				break
			}
			lineNum++
			if err != nil {
				return 0, nil, nil, nil, fmt.Errorf("baca baris %d pada %s: %w", lineNum, luarPath, err)
			}

			srcProvID := strings.TrimSpace(rec[col["id"]])
			idNegara := strings.TrimSpace(rec[col["id_negara"]])
			if srcProvID == "" {
				return 0, nil, nil, nil, fmt.Errorf("baris %d pada %s memiliki id kosong", lineNum, luarPath)
			}
			if idNegara == indonesiaSourceID {
				indoProvSourceIDs[srcProvID] = struct{}{}
				continue
			}

			negaraGenID, ok := negaraIDs[idNegara]
			if !ok {
				return 0, nil, nil, nil, fmt.Errorf("negara (%q) tidak ditemukan untuk provinsi_luar pada baris %d", idNegara, lineNum)
			}

			nama := strings.TrimSpace(rec[col["nama"]])
			if nama == "" {
				return 0, nil, nil, nil, fmt.Errorf("baris %d pada %s memiliki nama kosong", lineNum, luarPath)
			}

			id, err := producer.Next()
			if err != nil {
				return 0, nil, nil, nil, err
			}

			outRow[0], outRow[1], outRow[2], outRow[3] = id, negaraGenID, "", nama
			if err := out.Write(outRow); err != nil {
				return 0, nil, nil, nil, fmt.Errorf("tulis baris %d ke %s: %w", lineNum, outPath, err)
			}
			provLuarGenIDs[srcProvID] = id
			count++
		}
	}

	if err := out.Close(); err != nil {
		return 0, nil, nil, nil, fmt.Errorf("simpan %s: %w", outPath, err)
	}
	return count, provIDsByKode, provLuarGenIDs, indoProvSourceIDs, nil
}

func processKabupatenKotaMergedCSV(
	indoPath string,
	luarPath string,
	outPath string,
	producer *idProducer,
	provIDsByKode map[string]string,
	provLuarGenIDs map[string]string,
	indoProvSourceIDs map[string]struct{},
) (int, map[string]string, error) {
	out, err := newCSVOutput(outPath, []string{"id", "provinsi_id", "kode_wilayah", "nama"})
	if err != nil {
		return 0, nil, err
	}
	defer out.Close()

	kabIDsByKode := make(map[string]string, 550)
	count := 0

	// Bagian 1: Kabupaten/Kota Indonesia dari data/kabupaten_kota.csv (kode_wilayah 5 digit)
	{
		inFile, r, err := openCSVReader(indoPath)
		if err != nil {
			return 0, nil, err
		}
		defer inFile.Close()
		r.ReuseRecord = true

		if _, err := r.Read(); err != nil && !errors.Is(err, io.EOF) {
			return 0, nil, fmt.Errorf("baca header %s: %w", indoPath, err)
		}

		outRow := make([]string, 4)
		lineNum := 1
		for {
			rec, err := r.Read()
			if errors.Is(err, io.EOF) {
				break
			}
			lineNum++
			if err != nil {
				return 0, nil, fmt.Errorf("baca baris %d pada %s: %w", lineNum, indoPath, err)
			}
			if len(rec) != 2 {
				return 0, nil, fmt.Errorf("baris %d pada %s memiliki %d kolom, diharapkan 2", lineNum, indoPath, len(rec))
			}

			kode := strings.TrimSpace(rec[0])
			nama := strings.TrimSpace(rec[1])
			if classifyCode(kode) != 2 {
				return 0, nil, fmt.Errorf("kode_wilayah tidak valid untuk kabupaten_kota pada baris %d: %q", lineNum, kode)
			}

			parentCode := kode[:2]
			provGenID, ok := provIDsByKode[parentCode]
			if !ok {
				return 0, nil, fmt.Errorf("induk provinsi (%q) tidak ditemukan untuk kabupaten_kota %q pada baris %d", parentCode, kode, lineNum)
			}

			id, err := producer.Next()
			if err != nil {
				return 0, nil, err
			}

			outRow[0], outRow[1], outRow[2], outRow[3] = id, provGenID, kode, nama
			if err := out.Write(outRow); err != nil {
				return 0, nil, fmt.Errorf("tulis baris %d ke %s: %w", lineNum, outPath, err)
			}
			kabIDsByKode[kode] = id
			count++
		}
	}

	// Bagian 2: Kota/Kabupaten luar negeri dari data/kota_luar.csv (kecuali yang berinduk provinsi Indonesia; kode_wilayah NULL / kosong)
	{
		inFile, r, err := openCSVReader(luarPath)
		if err != nil {
			return 0, nil, err
		}
		defer inFile.Close()

		header, err := r.Read()
		if err != nil {
			return 0, nil, fmt.Errorf("baca header %s: %w", luarPath, err)
		}
		col, err := indexCSVHeader(header, []string{"id", "nama", "id_provinsi"}, luarPath)
		if err != nil {
			return 0, nil, err
		}

		outRow := make([]string, 4)
		lineNum := 1
		for {
			rec, err := r.Read()
			if errors.Is(err, io.EOF) {
				break
			}
			lineNum++
			if err != nil {
				return 0, nil, fmt.Errorf("baca baris %d pada %s: %w", lineNum, luarPath, err)
			}

			idProvinsi := strings.TrimSpace(rec[col["id_provinsi"]])
			if _, isIndo := indoProvSourceIDs[idProvinsi]; isIndo {
				continue
			}

			provGenID, ok := provLuarGenIDs[idProvinsi]
			if !ok {
				return 0, nil, fmt.Errorf("provinsi_luar (%q) tidak ditemukan untuk kota_luar pada baris %d", idProvinsi, lineNum)
			}

			nama := strings.TrimSpace(rec[col["nama"]])
			if nama == "" {
				return 0, nil, fmt.Errorf("baris %d pada %s memiliki nama kosong", lineNum, luarPath)
			}

			id, err := producer.Next()
			if err != nil {
				return 0, nil, err
			}

			outRow[0], outRow[1], outRow[2], outRow[3] = id, provGenID, "", nama
			if err := out.Write(outRow); err != nil {
				return 0, nil, fmt.Errorf("tulis baris %d ke %s: %w", lineNum, outPath, err)
			}
			count++
		}
	}

	if err := out.Close(); err != nil {
		return 0, nil, fmt.Errorf("simpan %s: %w", outPath, err)
	}
	return count, kabIDsByKode, nil
}

func processWilayahTableCSV(
	inPath string,
	outPath string,
	job levelJob,
	producer *idProducer,
	parentIDs map[string]string,
	retainIDs bool,
) (int, map[string]string, error) {
	inFile, r, err := openCSVReader(inPath)
	if err != nil {
		return 0, nil, err
	}
	defer inFile.Close()
	r.ReuseRecord = true

	// Lewati header input.
	if _, err := r.Read(); err != nil && !errors.Is(err, io.EOF) {
		return 0, nil, fmt.Errorf("baca header %s: %w", inPath, err)
	}

	outHeader := buildCSVHeader(job)
	out, err := newCSVOutput(outPath, outHeader)
	if err != nil {
		return 0, nil, err
	}
	defer out.Close()

	var currentIDs map[string]string
	if retainIDs {
		currentIDs = make(map[string]string, 256)
	}

	outRow := make([]string, len(outHeader))
	lineNum := 1
	count := 0

	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		lineNum++
		if err != nil {
			return 0, nil, fmt.Errorf("baca baris %d pada %s: %w", lineNum, inPath, err)
		}
		if len(rec) != job.expectedIn {
			return 0, nil, fmt.Errorf("baris %d pada %s memiliki %d kolom, diharapkan %d", lineNum, inPath, len(rec), job.expectedIn)
		}

		kode := strings.TrimSpace(rec[0])
		nama := strings.TrimSpace(rec[1])
		if classifyCode(kode) != job.level {
			return 0, nil, fmt.Errorf("kode_wilayah tidak valid untuk %s pada baris %d: %q", job.tableName, lineNum, kode)
		}

		id, err := producer.Next()
		if err != nil {
			return 0, nil, err
		}

		col := 0
		outRow[col] = id
		col++

		if job.fkColumn != "" {
			parentCode := kode[:job.parentSlice]
			parentID, ok := parentIDs[parentCode]
			if !ok {
				return 0, nil, fmt.Errorf("induk %s (%q) tidak ditemukan untuk %s %q pada baris %d", job.fkTable, parentCode, job.tableName, kode, lineNum)
			}
			outRow[col] = parentID
			col++
		}

		outRow[col] = kode
		col++
		outRow[col] = nama
		col++

		if job.hasKodePos {
			outRow[col] = strings.TrimSpace(rec[2])
		}

		if err := out.Write(outRow); err != nil {
			return 0, nil, fmt.Errorf("tulis baris %d ke %s: %w", lineNum, outPath, err)
		}

		if retainIDs {
			currentIDs[kode] = id
		}
		count++
	}

	if err := out.Close(); err != nil {
		return 0, nil, fmt.Errorf("simpan %s: %w", outPath, err)
	}

	return count, currentIDs, nil
}

func buildCSVHeader(job levelJob) []string {
	header := make([]string, 0, 5)
	header = append(header, "id")
	if job.fkColumn != "" {
		header = append(header, job.fkColumn)
	}
	header = append(header, "kode_wilayah", "nama")
	if job.hasKodePos {
		header = append(header, "kode_pos")
	}
	return header
}

func assignColumnTypes(tables []TableSummary, idType IDType, dialect SQLDialect) {
	byName := make(map[string]string, len(tables))

	for i := range tables {
		if idType == IDTypeUUIDv7 {
			if dialect == DialectMySQL {
				tables[i].IDSQLType = "CHAR(36)"
				tables[i].IDReason = "UUID v7 36 karakter string kanonik (RFC 9562)"
			} else {
				tables[i].IDSQLType = "UUID"
				tables[i].IDReason = "UUID v7 tipe native 128-bit (RFC 9562)"
			}
		} else {
			choice := selectIntType(dialect, tables[i].Rows)
			tables[i].IDSQLType = choice.SQLType
			tables[i].IDReason = choice.Reason
		}
		byName[tables[i].Name] = tables[i].IDSQLType
	}

	for i := range tables {
		for j := range tables[i].ForeignKeys {
			ref := tables[i].ForeignKeys[j].RefTable
			tables[i].ForeignKeys[j].SQLType = byName[ref]
		}
	}
}

func writeIDColumn(b *strings.Builder, tbl TableSummary, idType IDType, dialect SQLDialect) {
	if dialect == DialectMySQL {
		if idType == IDTypeInt {
			fmt.Fprintf(b, "    id %s NOT NULL AUTO_INCREMENT,\n", tbl.IDSQLType)
		} else {
			fmt.Fprintf(b, "    id %s NOT NULL,\n", tbl.IDSQLType)
		}
		return
	}
	if idType == IDTypeInt {
		fmt.Fprintf(b, "    id %s GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,\n", tbl.IDSQLType)
	} else {
		fmt.Fprintf(b, "    id %s PRIMARY KEY,\n", tbl.IDSQLType)
	}
}

func writeTableDDL(b *strings.Builder, tbl TableSummary, idType IDType, dialect SQLDialect) {
	fmt.Fprintf(b, "-- Tabel: %s (%d baris) | ID: %s (%s)\n", tbl.Name, tbl.Rows, tbl.IDSQLType, tbl.IDReason)
	fmt.Fprintf(b, "CREATE TABLE %s (\n", tbl.Name)
	writeIDColumn(b, tbl, idType, dialect)

	var constraints []string
	var indexes []struct {
		name string
		col  string
	}

	if dialect == DialectMySQL {
		constraints = append(constraints, "PRIMARY KEY (id)")
	}

	for _, fk := range tbl.ForeignKeys {
		nullability := "NOT NULL"
		if fk.Nullable {
			nullability = "NULL"
		}
		fmt.Fprintf(b, "    %s %s %s,\n", fk.Column, fk.SQLType, nullability)
		constraints = append(constraints, fmt.Sprintf(
			"CONSTRAINT fk_%s_%s FOREIGN KEY (%s) REFERENCES %s (id)",
			tbl.Name, fk.RefTable, fk.Column, fk.RefTable,
		))
		indexes = append(indexes, struct{ name, col string }{
			name: fmt.Sprintf("idx_%s_%s", tbl.Name, fk.Column),
			col:  fk.Column,
		})
	}

	switch tbl.Name {
	case "benua":
		b.WriteString("    benua VARCHAR(50) NOT NULL,\n")
		constraints = append(constraints, "CONSTRAINT uq_benua_benua UNIQUE (benua)")
	case "mata_uang":
		b.WriteString("    mata_uang VARCHAR(3) NOT NULL,\n")
		b.WriteString("    nama_mata_uang VARCHAR(100) NOT NULL,\n")
		b.WriteString("    simbol_mata_uang VARCHAR(20) NOT NULL,\n")
		constraints = append(constraints, "CONSTRAINT uq_mata_uang_mata_uang UNIQUE (mata_uang)")
	case "negara":
		b.WriteString("    nama VARCHAR(100) NOT NULL,\n")
		b.WriteString("    iso3 VARCHAR(3) NOT NULL,\n")
		b.WriteString("    iso2 VARCHAR(2) NOT NULL,\n")
		b.WriteString("    numeric_code VARCHAR(3) NOT NULL,\n")
		b.WriteString("    kode_telepon VARCHAR(10) NOT NULL,\n")
		b.WriteString("    emoji VARCHAR(16) NOT NULL,\n")
		b.WriteString("    emojiU VARCHAR(32) NOT NULL,\n")
		constraints = append(constraints,
			"CONSTRAINT uq_negara_iso3 UNIQUE (iso3)",
			"CONSTRAINT uq_negara_iso2 UNIQUE (iso2)",
			"CONSTRAINT uq_negara_numeric_code UNIQUE (numeric_code)",
		)
	case "provinsi":
		b.WriteString("    kode_wilayah VARCHAR(2) NULL,\n")
		b.WriteString("    nama VARCHAR(100) NOT NULL,\n")
		constraints = append(constraints, "CONSTRAINT uq_provinsi_kode_wilayah UNIQUE (kode_wilayah)")
	case "kabupaten_kota":
		b.WriteString("    kode_wilayah VARCHAR(5) NULL,\n")
		b.WriteString("    nama VARCHAR(100) NOT NULL,\n")
		constraints = append(constraints, "CONSTRAINT uq_kabupaten_kota_kode_wilayah UNIQUE (kode_wilayah)")
	case "kecamatan":
		b.WriteString("    kode_wilayah VARCHAR(8) NOT NULL,\n")
		b.WriteString("    nama VARCHAR(100) NOT NULL,\n")
		constraints = append(constraints, "CONSTRAINT uq_kecamatan_kode_wilayah UNIQUE (kode_wilayah)")
	case "desa_kelurahan":
		b.WriteString("    kode_wilayah VARCHAR(13) NOT NULL,\n")
		b.WriteString("    nama VARCHAR(100) NOT NULL,\n")
		b.WriteString("    kode_pos VARCHAR(5) NOT NULL,\n")
		constraints = append(constraints, "CONSTRAINT uq_desa_kelurahan_kode_wilayah UNIQUE (kode_wilayah)")
		indexes = append(indexes, struct{ name, col string }{
			name: "idx_desa_kelurahan_kode_pos",
			col:  "kode_pos",
		})
	}

	if dialect == DialectMySQL {
		for _, idx := range indexes {
			constraints = append(constraints, fmt.Sprintf("INDEX %s (%s)", idx.name, idx.col))
		}
		for i, c := range constraints {
			sep := ","
			if i == len(constraints)-1 {
				sep = ""
			}
			fmt.Fprintf(b, "    %s%s\n", c, sep)
		}
		b.WriteString(") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;\n\n")
		return
	}

	for i, c := range constraints {
		sep := ","
		if i == len(constraints)-1 {
			sep = ""
		}
		fmt.Fprintf(b, "    %s%s\n", c, sep)
	}
	b.WriteString(");\n")
	for _, idx := range indexes {
		fmt.Fprintf(b, "CREATE INDEX %s ON %s (%s);\n", idx.name, tbl.Name, idx.col)
	}
	b.WriteByte('\n')
}

func writeDDL(path string, stats GenerateStats) error {
	var b strings.Builder

	b.WriteString("-- ============================================================================\n")
	b.WriteString("-- DDL Wilayah Administrasi (Global & Indonesia)\n")
	fmt.Fprintf(&b, "-- Dialek      : %s\n", stats.Dialect)
	fmt.Fprintf(&b, "-- Tipe ID     : %s\n", stats.IDType)
	fmt.Fprintf(&b, "-- Digenerate  : %s\n", stats.GeneratedAt.Format(time.RFC3339))
	b.WriteString("-- Catatan     : Kolom kode_wilayah pada provinsi dan kabupaten_kota bernilai\n")
	b.WriteString("--               NULL untuk wilayah di luar Indonesia; benua_id pada negara\n")
	b.WriteString("--               bernilai NULL jika wilayah sumber tidak memiliki region.\n")
	b.WriteString("-- ============================================================================\n\n")

	// Drop tables in reverse dependency order for safe re-execution.
	for i := len(stats.Tables) - 1; i >= 0; i-- {
		fmt.Fprintf(&b, "DROP TABLE IF EXISTS %s;\n", stats.Tables[i].Name)
	}
	b.WriteByte('\n')

	for _, tbl := range stats.Tables {
		writeTableDDL(&b, tbl, stats.IDType, stats.Dialect)
	}

	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("tulis %s: %w", path, err)
	}
	return nil
}

func writeMetadata(path string, stats GenerateStats) error {
	var b strings.Builder

	b.WriteString("METADATA GENERATE DDL & CSV WILAYAH (GLOBAL & INDONESIA)\n")
	b.WriteString("========================================================\n")
	fmt.Fprintf(&b, "Waktu Generate : %s\n", stats.GeneratedAt.Format(time.RFC3339))
	fmt.Fprintf(&b, "Folder Output  : %s\n", stats.OutputDir)
	fmt.Fprintf(&b, "Pilihan ID     : %s\n", describeIDChoice(stats.IDType))
	fmt.Fprintf(&b, "Dialek SQL     : %s\n", stats.Dialect)
	fmt.Fprintf(&b, "Durasi Proses  : %v\n\n", stats.Duration)

	b.WriteString("RINGKASAN TABEL\n")
	b.WriteString("--------------------------------------------------------\n")
	for _, tbl := range stats.Tables {
		fmt.Fprintf(&b, "- %-15s | %6d baris | id: %-18s | %s\n", tbl.Name, tbl.Rows, tbl.IDSQLType, tbl.IDReason)
		for _, fk := range tbl.ForeignKeys {
			nullLabel := "NOT NULL"
			if fk.Nullable {
				nullLabel = "NULL"
			}
			fmt.Fprintf(&b, "  FK: %s (%s %s) -> %s(id)\n", fk.Column, fk.SQLType, nullLabel, fk.RefTable)
		}
	}

	b.WriteString("\nDAFTAR FILE\n")
	b.WriteString("--------------------------------------------------------\n")
	fmt.Fprintf(&b, "- %s\n", fileDDL)
	fmt.Fprintf(&b, "- %s\n", fileMetadata)
	for _, tbl := range stats.Tables {
		fmt.Fprintf(&b, "- %s\n", tbl.FileName)
	}

	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("tulis %s: %w", path, err)
	}
	return nil
}

func describeIDChoice(idType IDType) string {
	if idType == IDTypeUUIDv7 {
		return "UUID v7 (RFC 9562 monotonic)"
	}
	return "Integer efisien per tabel (menyesuaikan jumlah data)"
}
