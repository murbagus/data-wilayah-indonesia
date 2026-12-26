package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

func main() {
	if len(os.Args) == 1 {
		if err := runInteractive(os.Stdin, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	switch os.Args[1] {
	case "extract":
		if err := runExtract(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "generate":
		if err := runGenerate(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "help", "-h", "--help":
		printUsage()
	default:
		if strings.HasPrefix(os.Args[1], "-") {
			if err := runGenerate(os.Args[1:]); err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
			return
		}
		fmt.Fprintf(os.Stderr, "Subcommand tidak dikenal: %q\n\n", os.Args[1])
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Println(`Wilayah Indonesia Ekstraktor & Generator CLI

Penggunaan:
  wilayah-ekstraktor                       Mode interaktif di terminal
  wilayah-ekstraktor extract [flags]       Ekstrak source CSV ke folder data/
  wilayah-ekstraktor generate [flags]      Generate DDL & CSV ber-ID ke generate/<timestamp>/

Flag untuk 'extract':
  -wilayah string     Path ke file sumber wilayah.csv (default "source/wilayah.csv")
  -kodepos string     Path ke file sumber wilayah_kodepos.csv (default "source/wilayah_kodepos.csv")
  -countries string   Path ke file sumber countries.csv (default "source/countries.csv")
  -states string      Path ke file sumber states.csv (default "source/states.csv")
  -counties string    Path ke file sumber counties.csv (default "source/counties.csv")
  -out string         Folder output hasil ekstraksi (default "data")

Flag untuk 'generate':
  -data string        Folder sumber CSV hasil ekstraksi (default "data")
  -out string         Folder dasar output generate (default "generate")
  -id string          Jenis ID: int (efisien per tabel) atau uuidv7 (default "int")
  -dialect string     Dialek SQL DDL: postgres atau mysql (default "postgres")`)
}

func runExtract(args []string) error {
	fs := flag.NewFlagSet("extract", flag.ContinueOnError)
	wilayahPath := fs.String("wilayah", "source/wilayah.csv", "path ke file sumber wilayah.csv")
	kodePosPath := fs.String("kodepos", "source/wilayah_kodepos.csv", "path ke file sumber wilayah_kodepos.csv")
	countriesPath := fs.String("countries", "source/countries.csv", "path ke file sumber countries.csv")
	statesPath := fs.String("states", "source/states.csv", "path ke file sumber states.csv")
	countiesPath := fs.String("counties", "source/counties.csv", "path ke file sumber counties.csv")
	outputDir := fs.String("out", "data", "folder output hasil ekstraksi")
	if err := fs.Parse(args); err != nil {
		return err
	}

	stats, err := Extract(Config{
		WilayahPath:   *wilayahPath,
		KodePosPath:   *kodePosPath,
		CountriesPath: *countriesPath,
		StatesPath:    *statesPath,
		CountiesPath:  *countiesPath,
		OutputDir:     *outputDir,
	})
	if err != nil {
		return err
	}

	printExtractStats(stats)
	return nil
}

func runGenerate(args []string) error {
	fs := flag.NewFlagSet("generate", flag.ContinueOnError)
	dataDir := fs.String("data", "data", "folder sumber CSV hasil ekstraksi")
	outputDir := fs.String("out", "generate", "folder dasar output generate")
	idRaw := fs.String("id", "int", "jenis ID: int atau uuidv7")
	dialectRaw := fs.String("dialect", "postgres", "dialek SQL: postgres atau mysql")
	if err := fs.Parse(args); err != nil {
		return err
	}

	idType, err := ParseIDType(*idRaw)
	if err != nil {
		return err
	}
	dialect, err := ParseSQLDialect(*dialectRaw)
	if err != nil {
		return err
	}

	stats, err := Generate(GenerateConfig{
		DataDir:   *dataDir,
		OutputDir: *outputDir,
		IDType:    idType,
		Dialect:   dialect,
	})
	if err != nil {
		return err
	}

	printGenerateStats(stats)
	return nil
}

func runInteractive(in io.Reader, out io.Writer) error {
	reader := bufio.NewReader(in)

	fmt.Fprintln(out, "=== Wilayah Indonesia Ekstraktor CLI ===")
	fmt.Fprintln(out, "Pilih mode operasi:")
	fmt.Fprintln(out, "  1. Generate DDL & CSV baru dari data/ (dengan ID)")
	fmt.Fprintln(out, "  2. Ekstrak seluruh source CSV (wilayah, kodepos, countries, states, counties) ke data/")
	modeChoice, err := promptChoice(reader, out, "Pilihan [1/2] (default 1): ", "1", []string{"1", "2"})
	if err != nil {
		return err
	}

	if modeChoice == "2" {
		stats, err := Extract(Config{
			WilayahPath:   "source/wilayah.csv",
			KodePosPath:   "source/wilayah_kodepos.csv",
			CountriesPath: "source/countries.csv",
			StatesPath:    "source/states.csv",
			CountiesPath:  "source/counties.csv",
			OutputDir:     "data",
		})
		if err != nil {
			return err
		}
		printExtractStats(stats)
		return nil
	}

	fmt.Fprintln(out, "\nPilih jenis ID untuk setiap tabel:")
	fmt.Fprintln(out, "  1. Integer / BigInteger efisien (menyesuaikan jumlah data per tabel)")
	fmt.Fprintln(out, "  2. UUID Versi 7 (monotonic RFC 9562)")
	idChoice, err := promptChoice(reader, out, "Pilihan [1/2] (default 1): ", "1", []string{"1", "2"})
	if err != nil {
		return err
	}
	idType := IDTypeInt
	if idChoice == "2" {
		idType = IDTypeUUIDv7
	}

	fmt.Fprintln(out, "\nPilih dialek SQL untuk DDL:")
	fmt.Fprintln(out, "  1. PostgreSQL")
	fmt.Fprintln(out, "  2. MySQL / MariaDB")
	dialectChoice, err := promptChoice(reader, out, "Pilihan [1/2] (default 1): ", "1", []string{"1", "2"})
	if err != nil {
		return err
	}
	dialect := DialectPostgres
	if dialectChoice == "2" {
		dialect = DialectMySQL
	}

	fmt.Fprintln(out)
	stats, err := Generate(GenerateConfig{
		DataDir:   "data",
		OutputDir: "generate",
		IDType:    idType,
		Dialect:   dialect,
	})
	if err != nil {
		return err
	}
	printGenerateStats(stats)
	return nil
}

func promptChoice(r *bufio.Reader, out io.Writer, label, defaultVal string, valid []string) (string, error) {
	for {
		fmt.Fprint(out, label)
		line, err := r.ReadString('\n')
		if err != nil && err != io.EOF {
			return "", err
		}
		ans := strings.TrimSpace(line)
		if ans == "" {
			return defaultVal, nil
		}
		for _, v := range valid {
			if ans == v {
				return ans, nil
			}
		}
		if err == io.EOF {
			return "", fmt.Errorf("pilihan tidak valid: %q", ans)
		}
		fmt.Fprintf(out, "Pilihan tidak valid (%q), coba lagi.\n", ans)
	}
}

func printExtractStats(stats Stats) {
	totalWilayah := stats.Provinsi + stats.KabupatenKota + stats.Kecamatan + stats.DesaKelurahan
	fmt.Println("Ekstraksi selesai.")
	fmt.Printf("  %-22s : %d baris\n", fileBenua, stats.Benua)
	fmt.Printf("  %-22s : %d baris\n", fileMataUang, stats.MataUang)
	fmt.Printf("  %-22s : %d baris\n", fileNegara, stats.Negara)
	fmt.Printf("  %-22s : %d baris (sub-level dilewati: %d)\n", fileProvinsiLuar, stats.ProvinsiLuar, stats.ProvinsiLuarSkipped)
	fmt.Printf("  %-22s : %d baris (parent_id dilewati: %d, tanpa provinsi valid: %d)\n", fileKotaLuar, stats.KotaLuar, stats.KotaLuarSkippedParent, stats.KotaLuarSkippedNoState)
	fmt.Printf("  %-22s : %d baris\n", fileProvinsi, stats.Provinsi)
	fmt.Printf("  %-22s : %d baris\n", fileKabupatenKota, stats.KabupatenKota)
	fmt.Printf("  %-22s : %d baris\n", fileKecamatan, stats.Kecamatan)
	fmt.Printf("  %-22s : %d baris\n", fileDesaKelurahan, stats.DesaKelurahan)
	fmt.Printf("  %-22s : %d baris\n", "Total wilayah ID", totalWilayah)
	fmt.Printf("  %-22s : %d entri\n", "Kode pos dimuat", stats.KodePosLoaded)
	fmt.Printf("  %-22s : %d baris\n", "Kode pos dilewati", stats.KodePosSkipped)
	fmt.Printf("  %-22s : %d baris\n", "Desa tanpa kode pos", stats.MissingKodePos)
	fmt.Printf("  %-22s : %v\n", "Durasi", stats.Duration)
}

func printGenerateStats(stats GenerateStats) {
	fmt.Println("Generate DDL & CSV selesai.")
	fmt.Printf("  %-18s : %s\n", "Folder output", stats.OutputDir)
	fmt.Printf("  %-18s : %s\n", "Pilihan ID", describeIDChoice(stats.IDType))
	fmt.Printf("  %-18s : %s\n", "Dialek SQL", stats.Dialect)
	fmt.Printf("  %-18s : %s\n", "Waktu generate", stats.GeneratedAt.Format("2006-01-02 15:04:05 MST"))
	for _, tbl := range stats.Tables {
		fmt.Printf("  %-18s : %d baris (id: %s)\n", tbl.Name, tbl.Rows, tbl.IDSQLType)
	}
	fmt.Printf("  %-18s : %v\n", "Durasi", stats.Duration)
}
