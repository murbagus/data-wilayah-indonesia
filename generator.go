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

// TableSummary stores metadata for a single generated table.
type TableSummary struct {
	Name       string
	FileName   string
	Rows       int
	IDSQLType  string
	IDReason   string
	FKColumn   string
	FKTable    string
	FKSQLType  string
	HasKodePos bool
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

	jobs := []levelJob{
		{
			tableName:  "provinsi",
			fileName:   fileProvinsi,
			level:      1,
			expectedIn: 2,
		},
		{
			tableName:   "kabupaten_kota",
			fileName:    fileKabupatenKota,
			level:       2,
			expectedIn:  2,
			parentSlice: 2,
			fkColumn:    "provinsi_id",
			fkTable:     "provinsi",
		},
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

	producer := newIDProducer(idType)
	var parentIDs map[string]string
	summaries := make([]TableSummary, len(jobs))

	for idx, job := range jobs {
		producer.ResetSequence()
		retainForChildren := idx < len(jobs)-1

		count, currentIDs, err := processTableCSV(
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

		summaries[idx] = TableSummary{
			Name:       job.tableName,
			FileName:   job.fileName,
			Rows:       count,
			FKColumn:   job.fkColumn,
			FKTable:    job.fkTable,
			HasKodePos: job.hasKodePos,
		}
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

func processTableCSV(
	inPath string,
	outPath string,
	job levelJob,
	producer *idProducer,
	parentIDs map[string]string,
	retainIDs bool,
) (int, map[string]string, error) {
	inFile, err := os.Open(inPath)
	if err != nil {
		return 0, nil, fmt.Errorf("buka %s: %w", inPath, err)
	}
	defer inFile.Close()

	br := bufio.NewReaderSize(inFile, ioBufferSize)
	if err := stripUTF8BOM(br); err != nil {
		return 0, nil, fmt.Errorf("baca BOM %s: %w", inPath, err)
	}

	r := csv.NewReader(br)
	r.TrimLeadingSpace = true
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
		if tables[i].FKTable != "" {
			tables[i].FKSQLType = byName[tables[i].FKTable]
		}
	}
}

func kodeWilayahLen(tableName string) int {
	switch tableName {
	case "provinsi":
		return 2
	case "kabupaten_kota":
		return 5
	case "kecamatan":
		return 8
	default:
		return 13
	}
}

func writeDDL(path string, stats GenerateStats) error {
	var b strings.Builder

	b.WriteString("-- ============================================================================\n")
	b.WriteString("-- DDL Wilayah Administrasi Indonesia\n")
	fmt.Fprintf(&b, "-- Dialek      : %s\n", stats.Dialect)
	fmt.Fprintf(&b, "-- Tipe ID     : %s\n", stats.IDType)
	fmt.Fprintf(&b, "-- Digenerate  : %s\n", stats.GeneratedAt.Format(time.RFC3339))
	b.WriteString("-- ============================================================================\n\n")

	// Drop tables in reverse dependency order for safe re-execution.
	for i := len(stats.Tables) - 1; i >= 0; i-- {
		fmt.Fprintf(&b, "DROP TABLE IF EXISTS %s;\n", stats.Tables[i].Name)
	}
	b.WriteByte('\n')

	for _, tbl := range stats.Tables {
		kodeLen := kodeWilayahLen(tbl.Name)
		fmt.Fprintf(&b, "-- Tabel: %s (%d baris) | ID: %s (%s)\n", tbl.Name, tbl.Rows, tbl.IDSQLType, tbl.IDReason)
		fmt.Fprintf(&b, "CREATE TABLE %s (\n", tbl.Name)

		if stats.Dialect == DialectMySQL {
			if stats.IDType == IDTypeInt {
				fmt.Fprintf(&b, "    id %s NOT NULL AUTO_INCREMENT,\n", tbl.IDSQLType)
			} else {
				fmt.Fprintf(&b, "    id %s NOT NULL,\n", tbl.IDSQLType)
			}
		} else {
			if stats.IDType == IDTypeInt {
				fmt.Fprintf(&b, "    id %s GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,\n", tbl.IDSQLType)
			} else {
				fmt.Fprintf(&b, "    id %s PRIMARY KEY,\n", tbl.IDSQLType)
			}
		}

		if tbl.FKColumn != "" {
			fmt.Fprintf(&b, "    %s %s NOT NULL,\n", tbl.FKColumn, tbl.FKSQLType)
		}
		fmt.Fprintf(&b, "    kode_wilayah VARCHAR(%d) NOT NULL,\n", kodeLen)
		if tbl.HasKodePos {
			b.WriteString("    nama VARCHAR(100) NOT NULL,\n")
			b.WriteString("    kode_pos VARCHAR(5) NOT NULL,\n")
		} else {
			b.WriteString("    nama VARCHAR(100) NOT NULL,\n")
		}

		if stats.Dialect == DialectMySQL {
			b.WriteString("    PRIMARY KEY (id),\n")
		}
		fmt.Fprintf(&b, "    CONSTRAINT uq_%s_kode_wilayah UNIQUE (kode_wilayah)", tbl.Name)

		if tbl.FKColumn != "" {
			fmt.Fprintf(&b, ",\n    CONSTRAINT fk_%s_%s FOREIGN KEY (%s) REFERENCES %s (id)", tbl.Name, tbl.FKTable, tbl.FKColumn, tbl.FKTable)
		}

		if stats.Dialect == DialectMySQL {
			if tbl.FKColumn != "" {
				fmt.Fprintf(&b, ",\n    INDEX idx_%s_%s (%s)", tbl.Name, tbl.FKColumn, tbl.FKColumn)
			}
			if tbl.HasKodePos {
				fmt.Fprintf(&b, ",\n    INDEX idx_%s_kode_pos (kode_pos)", tbl.Name)
			}
			b.WriteString("\n) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;\n\n")
		} else {
			b.WriteString("\n);\n")
			if tbl.FKColumn != "" {
				fmt.Fprintf(&b, "CREATE INDEX idx_%s_%s ON %s (%s);\n", tbl.Name, tbl.FKColumn, tbl.Name, tbl.FKColumn)
			}
			if tbl.HasKodePos {
				fmt.Fprintf(&b, "CREATE INDEX idx_%s_kode_pos ON %s (kode_pos);\n", tbl.Name, tbl.Name)
			}
			b.WriteByte('\n')
		}
	}

	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("tulis %s: %w", path, err)
	}
	return nil
}

func writeMetadata(path string, stats GenerateStats) error {
	var b strings.Builder

	b.WriteString("METADATA GENERATE DDL & CSV WILAYAH INDONESIA\n")
	b.WriteString("=============================================\n")
	fmt.Fprintf(&b, "Waktu Generate : %s\n", stats.GeneratedAt.Format(time.RFC3339))
	fmt.Fprintf(&b, "Folder Output  : %s\n", stats.OutputDir)
	fmt.Fprintf(&b, "Pilihan ID     : %s\n", describeIDChoice(stats.IDType))
	fmt.Fprintf(&b, "Dialek SQL     : %s\n", stats.Dialect)
	fmt.Fprintf(&b, "Durasi Proses  : %v\n\n", stats.Duration)

	b.WriteString("RINGKASAN TABEL\n")
	b.WriteString("---------------------------------------------\n")
	for _, tbl := range stats.Tables {
		fmt.Fprintf(&b, "- %-15s | %6d baris | id: %-18s | %s\n", tbl.Name, tbl.Rows, tbl.IDSQLType, tbl.IDReason)
		if tbl.FKColumn != "" {
			fmt.Fprintf(&b, "  FK: %s (%s) -> %s(id)\n", tbl.FKColumn, tbl.FKSQLType, tbl.FKTable)
		}
	}

	b.WriteString("\nDAFTAR FILE\n")
	b.WriteString("---------------------------------------------\n")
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
