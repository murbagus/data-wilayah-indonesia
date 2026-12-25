package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	wilayahPath := flag.String("wilayah", "source/wilayah.csv", "path ke file sumber wilayah.csv")
	kodePosPath := flag.String("kodepos", "source/wilayah_kodepos.csv", "path ke file sumber wilayah_kodepos.csv")
	outputDir := flag.String("out", "data", "folder output hasil ekstraksi")
	flag.Parse()

	cfg := Config{
		WilayahPath: *wilayahPath,
		KodePosPath: *kodePosPath,
		OutputDir:   *outputDir,
	}

	stats, err := Extract(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	total := stats.Provinsi + stats.KabupatenKota + stats.Kecamatan + stats.DesaKelurahan
	fmt.Println("Ekstraksi selesai.")
	fmt.Printf("  %-20s : %d baris\n", fileProvinsi, stats.Provinsi)
	fmt.Printf("  %-20s : %d baris\n", fileKabupatenKota, stats.KabupatenKota)
	fmt.Printf("  %-20s : %d baris\n", fileKecamatan, stats.Kecamatan)
	fmt.Printf("  %-20s : %d baris\n", fileDesaKelurahan, stats.DesaKelurahan)
	fmt.Printf("  %-20s : %d baris\n", "Total wilayah", total)
	fmt.Printf("  %-20s : %d entri\n", "Kode pos dimuat", stats.KodePosLoaded)
	fmt.Printf("  %-20s : %d baris\n", "Kode pos dilewati", stats.KodePosSkipped)
	fmt.Printf("  %-20s : %d baris\n", "Desa tanpa kode pos", stats.MissingKodePos)
	fmt.Printf("  %-20s : %v\n", "Durasi", stats.Duration)
}
