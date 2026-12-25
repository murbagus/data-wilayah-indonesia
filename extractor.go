package main

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	ioBufferSize       = 256 * 1024
	initialKodePosCap  = 85000
	fileProvinsi       = "provinsi.csv"
	fileKabupatenKota  = "kabupaten_kota.csv"
	fileKecamatan      = "kecamatan.csv"
	fileDesaKelurahan  = "desa_kelurahan.csv"
)

// Config holds input and output paths for extraction.
type Config struct {
	WilayahPath string
	KodePosPath string
	OutputDir   string
}

// Stats summarizes extracted counts and execution duration.
type Stats struct {
	Provinsi       int
	KabupatenKota  int
	Kecamatan      int
	DesaKelurahan  int
	KodePosLoaded  int
	KodePosSkipped int
	MissingKodePos int
	Duration       time.Duration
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

// Extract splits source wilayah CSV into 4 hierarchy CSV files and joins postal codes for desa/kelurahan.
func Extract(cfg Config) (Stats, error) {
	start := time.Now()
	var stats Stats

	kodePosMap, skipped, err := loadKodePos(cfg.KodePosPath)
	if err != nil {
		return stats, err
	}
	stats.KodePosLoaded = len(kodePosMap)
	stats.KodePosSkipped = skipped

	if err := os.MkdirAll(cfg.OutputDir, 0o755); err != nil {
		return stats, fmt.Errorf("buat folder output %s: %w", cfg.OutputDir, err)
	}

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
