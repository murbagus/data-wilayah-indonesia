# Wilayah Indonesia Ekstraktor

Repositori ini berisi data wilayah administrasi pemerintahan Indonesia, pemetaan kode pos, data negara, benua, mata uang, dan provinsi/negara bagian dunia, serta aplikasi CLI berbasis **Go** (hanya *standard library*) untuk:

1. Mengekstrak file sumber di `source/` (`wilayah.csv`, `wilayah_kodepos.csv`, `countries.csv`, `states.csv`, dan `counties.csv`) menjadi 9 file CSV bersih di folder `data/`.
2. Menghasilkan **DDL SQL** (`postgres` atau `mysql`), **7 file CSV baru ber-ID** (mendukung **Integer efisien per tabel** maupun **UUID v7** monotonic RFC 9562) lengkap dengan relasi *foreign key*, penggabungan `provinsi` & `kabupaten_kota` Indonesia dan luar negeri, serta **`metadata.txt`** di dalam folder bertimestamp `generate/<YYYYMMDD_HHMMSS>/`.

## Tujuan Proyek

Proyek ini dibuat untuk menyediakan **skema database wilayah geografis global & administrasi Indonesia yang menggunakan *surrogate key* (`id`) terpisah**—bukan menjadikan `kode_wilayah` atau ID bawaan sumber eksternal sebagai *primary key*—sehingga:

- Relasi antar tabel (`benua` → `negara`, `mata_uang` → `negara`, `negara` → `provinsi` → `kabupaten_kota` → `kecamatan` → `desa_kelurahan`) konsisten menggunakan tipe ID pilihan (`int` atau `uuidv7`).
- Perubahan atau pemekaran `kode_wilayah` Indonesia di masa mendatang tidak merusak integritas relasi, sambil tetap mempertahankan `kode_wilayah` unik (dan `NULL` untuk provinsi maupun kabupaten/kota di luar Indonesia).
- Data `kode_pos` terintegrasi langsung ke dalam tabel `desa_kelurahan`.

## Struktur Proyek

```text
.
├── source/                  # Data mentah SQL & CSV sumber (cahyadsn & dr5hn)
│   ├── wilayah.sql
│   ├── wilayah.csv
│   ├── wilayah_kodepos.sql
│   ├── wilayah_kodepos.csv
│   ├── countries.csv
│   ├── states.csv
│   └── counties.csv
├── data/                    # Hasil ekstraksi CSV bersih dari source/
│   ├── benua.csv
│   ├── mata_uang.csv
│   ├── negara.csv
│   ├── provinsi_luar.csv
│   ├── kota_luar.csv
│   ├── provinsi.csv
│   ├── kabupaten_kota.csv
│   ├── kecamatan.csv
│   └── desa_kelurahan.csv
├── generate/                # Output hasil generate DDL, CSV ber-ID, & metadata.txt per timestamp
├── main.go                  # Entry point CLI (mode interaktif & subcommand)
├── extractor.go             # Ekstraktor source CSV -> data/
├── generator.go             # Generator DDL, CSV ber-ID + FK, & metadata.txt
├── uuidv7.go                # Generator UUID v7 monotonic (RFC 9562)
├── extractor_test.go        # Unit & integration test ekstraktor
├── generator_test.go        # Unit & integration test generator & UUID v7
└── go.mod
```

## Penggunaan CLI

### 1. Mode Interaktif

Jalankan tanpa argumen untuk memilih operasi (`extract` atau `generate`), jenis ID (`int` atau `uuidv7`), serta dialek SQL (`postgres` atau `mysql`) secara interaktif di terminal:

```bash
go run .
```

### 2. Subcommand `extract` (`source/` → `data/`)

Mengekstrak seluruh dataset sumber ke folder `data/`:
- Memecah `source/countries.csv` menjadi `data/benua.csv`, `data/mata_uang.csv`, dan `data/negara.csv`.
- Mengekstrak subdivisi *top-level* (`parent_id` kosong/NULL, setara provinsi/negara bagian) dari `source/states.csv` ke `data/provinsi_luar.csv`.
- Mengekstrak subdivisi tingkat 2 (`parent_id` kosong/NULL dan `state_id` valid pada `provinsi_luar.csv`, setara kabupaten/kota) dari `source/counties.csv` ke `data/kota_luar.csv`.
- Memecah `source/wilayah.csv` menjadi 4 file CSV sesuai level wilayah Indonesia dan menggabungkan `kode_pos` dari `source/wilayah_kodepos.csv` ke `data/desa_kelurahan.csv`.

```bash
go run . extract
```

Flag yang tersedia:
- `-wilayah` — path file sumber wilayah Indonesia (default: `source/wilayah.csv`)
- `-kodepos` — path file sumber kode pos Indonesia (default: `source/wilayah_kodepos.csv`)
- `-countries` — path file sumber negara global (default: `source/countries.csv`)
- `-states` — path file sumber provinsi/state global (default: `source/states.csv`)
- `-counties` — path file sumber kabupaten/kota/county global (default: `source/counties.csv`)
- `-out` — folder output hasil ekstraksi (default: `data`)

Output di folder `data/`:

| File | Kolom | Jumlah Data | Keterangan |
| :--- | :--- | ---: | :--- |
| `data/benua.csv` | `id_benua,benua` | 6 | Unik dari `region_id` & `region` pada `countries.csv` |
| `data/mata_uang.csv` | `id,mata_uang,nama_mata_uang,simbol_mata_uang` | 154 | Unik dari `currency`, `currency_name`, `currency_symbol` |
| `data/negara.csv` | `id,id_benua,id_mata_uang,nama,iso3,iso2,numeric_code,kode_telepon,emoji,emojiU` | 250 | `id_benua` kosong untuk 2 wilayah tanpa `region` |
| `data/provinsi_luar.csv` | `id,nama,id_negara` | 3.895 | Subdivisi *top-level* (`parent_id` kosong); 1.432 sub-level dilewati |
| `data/kota_luar.csv` | `id,nama,id_provinsi` | 11.637 | `parent_id` kosong & `state_id` valid di `provinsi_luar.csv` (2.966 `parent_id` + 600 tanpa provinsi valid dilewati) |
| `data/provinsi.csv` | `kode_wilayah,nama` | 38 | Provinsi Indonesia (Kepmendagri) |
| `data/kabupaten_kota.csv` | `kode_wilayah,nama` | 514 | Kabupaten/Kota Indonesia |
| `data/kecamatan.csv` | `kode_wilayah,nama` | 7.285 | Kecamatan Indonesia |
| `data/desa_kelurahan.csv` | `kode_wilayah,nama,kode_pos` | 83.762 | Desa/Kelurahan Indonesia + kode pos |

### 3. Subcommand `generate` (`data/` → `generate/<timestamp>/`)

Membuat folder baru bertimestamp di dalam `generate/` berisi `ddl.sql`, 7 file CSV ber-ID yang saling berelasi, serta `metadata.txt`:

```bash
# Integer efisien per tabel + DDL PostgreSQL (default)
go run . generate -id int -dialect postgres

# UUID v7 monotonic + DDL MySQL / MariaDB
go run . generate -id uuidv7 -dialect mysql
```

Flag yang tersedia:
- `-data` — folder sumber CSV hasil ekstraksi (default: `data`)
- `-out` — folder dasar output generate (default: `generate`)
- `-id` — pilihan tipe ID: `int` atau `uuidv7` (default: `int`)
- `-dialect` — dialek SQL DDL: `postgres` atau `mysql` (default: `postgres`)

#### Aturan Pemetaan & Penggabungan saat `generate`

1. **ID sumber digantikan:** Kolom `id` / `id_benua` bawaan pada `data/benua.csv`, `data/mata_uang.csv`, `data/negara.csv`, `data/provinsi_luar.csv`, dan `data/kota_luar.csv` hanya digunakan sebagai kunci referensi sementara untuk memetakan relasi; seluruh `id` pada output `generate/` dihasilkan baru sesuai pilihan `-id` (`int` atau `uuidv7`).
2. **Penggabungan `provinsi` & `kabupaten_kota` (deteksi Indonesia dinamis dari data):**
   - Negara Indonesia dideteksi langsung dari `data/negara.csv` (`iso2 = ID`) tanpa konstanta ID bawaan sumber.
   - `generate/<timestamp>/provinsi.csv` menggabungkan 38 provinsi Indonesia dari `data/provinsi.csv` dengan 3.850 provinsi luar negeri dari `data/provinsi_luar.csv` (baris dengan `id_negara` milik Indonesia otomatis dikecualikan), total **3.888 baris**.
   - `generate/<timestamp>/kabupaten_kota.csv` menggabungkan 514 kabupaten/kota Indonesia dari `data/kabupaten_kota.csv` dengan 11.129 kabupaten/kota luar negeri dari `data/kota_luar.csv` (baris yang `id_provinsi`-nya termasuk provinsi Indonesia pada `data/provinsi_luar.csv` otomatis dikecualikan secara dinamis), total **11.643 baris**.
3. **Kolom nullable:**
   - `provinsi.kode_wilayah` (`VARCHAR(2) NULL`, `UNIQUE`): terisi kode 2 digit untuk provinsi Indonesia, dan `NULL` (kosong di CSV) untuk provinsi luar negeri.
   - `kabupaten_kota.kode_wilayah` (`VARCHAR(5) NULL`, `UNIQUE`): terisi kode 5 digit (`xx.xx`) untuk kabupaten/kota Indonesia, dan `NULL` (kosong di CSV) untuk kabupaten/kota luar negeri.
   - `negara.benua_id` (`NULL`): kosong/`NULL` untuk wilayah yang tidak memiliki `region` pada sumber (`Bouvet Island` dan `Heard Island and McDonald Islands`).

#### Skema & Efisiensi Pemilihan ID

| Tabel | Jumlah Baris | Kolom CSV Baru | Tipe ID (`-id int`, PostgreSQL) | Tipe ID (`-id int`, MySQL) | Tipe ID (`-id uuidv7`) |
| :--- | ---: | :--- | :--- | :--- | :--- |
| `benua` | 6 | `id,benua` | `SMALLINT` | `TINYINT UNSIGNED` | `UUID` / `CHAR(36)` |
| `mata_uang` | 154 | `id,mata_uang,nama_mata_uang,simbol_mata_uang` | `SMALLINT` | `TINYINT UNSIGNED` | `UUID` / `CHAR(36)` |
| `negara` | 250 | `id,benua_id,mata_uang_id,nama,iso3,iso2,numeric_code,kode_telepon,emoji,emojiU` | `SMALLINT` | `TINYINT UNSIGNED` | `UUID` / `CHAR(36)` |
| `provinsi` | 3.888 | `id,negara_id,kode_wilayah,nama` | `SMALLINT` | `SMALLINT UNSIGNED` | `UUID` / `CHAR(36)` |
| `kabupaten_kota` | 11.643 | `id,provinsi_id,kode_wilayah,nama` | `SMALLINT` | `SMALLINT UNSIGNED` | `UUID` / `CHAR(36)` |
| `kecamatan` | 7.285 | `id,kabupaten_kota_id,kode_wilayah,nama` | `SMALLINT` | `SMALLINT UNSIGNED` | `UUID` / `CHAR(36)` |
| `desa_kelurahan` | 83.762 | `id,kecamatan_id,kode_wilayah,nama,kode_pos` | `INTEGER` | `INT UNSIGNED` | `UUID` / `CHAR(36)` |

Setiap eksekusi `generate` menghasilkan folder baru `generate/<YYYYMMDD_HHMMSS>/` berisi:
- `ddl.sql` — skrip DDL lengkap (`DROP TABLE IF EXISTS`, `CREATE TABLE`, `PRIMARY KEY`, `UNIQUE`, `FOREIGN KEY`, dan `INDEX`).
- `benua.csv`, `mata_uang.csv`, `negara.csv`, `provinsi.csv`, `kabupaten_kota.csv`, `kecamatan.csv`, `desa_kelurahan.csv` — data CSV dengan `id` dan *foreign key* yang sudah terpetakan.
- `metadata.txt` — catatan waktu generate (RFC 3339), pilihan ID, dialek SQL, rincian tipe kolom & relasi FK per tabel, serta durasi eksekusi.

### 4. Pengujian

```bash
go test -v ./...
go vet ./...
```

## Sumber Data & Lisensi

Data pada proyek ini bersumber dari dua repositori terbuka:

1. **Wilayah & Kode Pos Indonesia — Cahya DSN (`cahyadsn`)** (**MIT License**):
   - [cahyadsn/wilayah](https://github.com/cahyadsn/wilayah) (`db/wilayah.sql`) — Kode dan data wilayah administrasi pemerintahan Indonesia (provinsi, kabupaten/kota, kecamatan, hingga desa/kelurahan).
   - [cahyadsn/wilayah_kodepos](https://github.com/cahyadsn/wilayah_kodepos) (`db/wilayah_kodepos.sql`) — Pemetaan kode pos 5 digit terhadap kode wilayah level 4 (desa/kelurahan).
2. **Negara & Provinsi/State Dunia — Darshan Gada (`dr5hn`)** (**ODbL-1.0 / CC-BY-4.0**):
   - [dr5hn/countries-states-cities-database](https://github.com/dr5hn/countries-states-cities-database) (`csv/countries.csv`, `csv/states.csv`, dan `csv/counties.csv`) — Daftar negara dunia (kode ISO, kode telepon, emoji, benua/region, mata uang) serta subdivisi administratif negara (*states/provinces* dan *counties/districts*).

> **Catatan versi regulasi Indonesia:** Snapshot file SQL pada repositori ini mengacu pada **Kepmendagri No. 300.2.2-2138 Tahun 2025**. Repositori hulu [cahyadsn/wilayah](https://github.com/cahyadsn/wilayah) mungkin memiliki revisi lebih baru.

## Daftar File Sumber & Ringkasan Data

| File | Format | Kolom / Pemetaan | Jumlah Data | Keterangan |
| :--- | :--- | :--- | ---: | :--- |
| `source/wilayah.sql` | SQL | `kode`, `nama` | 91.599 | 38 blok `INSERT` (satu blok per provinsi) |
| `source/wilayah.csv` | CSV | `kode_wilayah`, `nama` | 91.599 | Hasil konversi `wilayah.sql` (+ 1 baris header = 91.600 baris) |
| `source/wilayah_kodepos.sql` | SQL | `kode`, `kodepos` | 83.762 | 84 blok batch `INSERT` (per 1.000 baris) |
| `source/wilayah_kodepos.csv` | CSV | `kode_wilayah`, `kode_pos` | 83.762 | Hasil konversi `wilayah_kodepos.sql` (+ 1 baris header) |
| `source/countries.csv` | CSV | `id`, `name`, `iso3`, `iso2`, `numeric_code`, `phonecode`, `currency*`, `region*`, `emoji*`, dll. | 250 | Sumber untuk `benua.csv`, `mata_uang.csv`, dan `negara.csv` |
| `source/states.csv` | CSV | `id`, `name`, `country_id`, `parent_id`, dll. | 5.327 | 3.895 baris *top-level* (`parent_id` kosong) diekstrak ke `provinsi_luar.csv` |
| `source/counties.csv` | CSV | `id`, `name`, `state_id`, `parent_id`, dll. | 15.203 | 11.637 baris (`parent_id` kosong & `state_id` valid) diekstrak ke `kota_luar.csv` |

### Hierarki Level Wilayah Indonesia (`wilayah`)

| Level | Tingkat Wilayah | Format Kode | Panjang | Jumlah Data |
| :---: | :--- | :--- | :---: | ---: |
| 1 | Provinsi | `xx` | 2 karakter | 38 |
| 2 | Kabupaten/Kota | `xx.xx` | 5 karakter | 514 |
| 3 | Kecamatan | `xx.xx.xx` | 8 karakter | 7.285 |
| 4 | Desa/Kelurahan | `xx.xx.xx.xxxx` | 13 karakter | 83.762 |

**Relasi antar dataset:** Kolom `kode_wilayah` pada `wilayah_kodepos` berelasi 1-ke-1 dengan data level 4 (desa/kelurahan, panjang 13 karakter) pada kolom `kode_wilayah` di `wilayah`.

## Perbandingan Sample SQL vs CSV

### `wilayah.sql` vs `wilayah.csv`

| Kasus | Sample `wilayah.sql` | Sample `wilayah.csv` |
| :--- | :--- | :--- |
| Baris normal (provinsi) | `('11','Aceh'),` | `"11","Aceh"` |
| Baris normal (kabupaten) | `('11.01','Kabupaten Aceh Selatan'),` | `"11.01","Kabupaten Aceh Selatan"` |
| Petik tunggal ter-escape (`''`) | `('11.01.02.2018','Pasi Kuala Ba''u'),` | `"11.01.02.2018","Pasi Kuala Ba'u"` |
| Koma di dalam nama wilayah | `('12.07.28.1007','Lubuk Pakam I,II'),` | `"12.07.28.1007","Lubuk Pakam I,II"` |

Pembungkusan nilai dengan petik ganda (`"..."`) wajib dipertahankan pada CSV agar nama wilayah yang mengandung koma (misalnya `Lubuk Pakam I,II`) tetap terbaca sebagai satu kolom yang utuh.

### `wilayah_kodepos.sql` vs `wilayah_kodepos.csv`

Bagian awal dan batch pada `wilayah_kodepos.sql` menyertakan pernyataan optimasi MySQL/InnoDB serta pernyataan penutup di akhir file:

```sql
SET NAMES utf8mb4;
SET FOREIGN_KEY_CHECKS=0;
SET SQL_MODE='NO_AUTO_VALUE_ON_ZERO';
SET AUTOCOMMIT=0;
START TRANSACTION;

ALTER TABLE wilayah_kodepos DISABLE KEYS;

INSERT INTO wilayah_kodepos(kode,kodepos)
VALUES
('11.01.01.2001', '23773'),
('11.01.01.2002', '23773'),
...
('96.71.10.1004', '98412');

ALTER TABLE wilayah_kodepos ENABLE KEYS;

SET FOREIGN_KEY_CHECKS=1;
COMMIT;
```

Hasil konversi yang diharapkan pada `wilayah_kodepos.csv`:

```csv
kode_wilayah, kode_pos
"11.01.01.2001", "23773"
"11.01.01.2002", "23773"
```

## Panduan Pembuatan Data CSV Sumber

### 1. Konversi `wilayah.sql` ke `wilayah.csv`

1. Hapus blok komentar lisensi (`/* ... */`), pernyataan DDL (`DROP TABLE`, `CREATE TABLE`, `CREATE INDEX`), komentar pemisah provinsi (`-- Provinsi ...`), serta seluruh header `INSERT INTO wilayah (kode, nama)` dan `VALUES` (38 blok).
2. Konversi setiap tuple `('kode','nama'),` atau `('kode','nama');` menjadi baris CSV dengan tanda petik ganda `"kode","nama"` agar nama wilayah yang mengandung koma tetap valid sebagai satu kolom.
3. Ubah *escape* petik tunggal ganda SQL (`''`) pada kolom `nama` menjadi satu petik tunggal (`'`).
4. Tambahkan header `kode_wilayah, nama` di baris pertama (atau `kode_wilayah,nama` tanpa spasi bila menginginkan format RFC 4180 ketat).

### 2. Konversi `wilayah_kodepos.sql` ke `wilayah_kodepos.csv`

1. Hapus blok komentar lisensi (`/* ... */`), pernyataan DDL (`DROP TABLE`, `CREATE TABLE`), pernyataan transaksi dan optimasi di awal file (`SET NAMES`, `SET FOREIGN_KEY_CHECKS=0`, `SET SQL_MODE`, `SET AUTOCOMMIT=0`, `START TRANSACTION`, `ALTER TABLE ... DISABLE KEYS`), seluruh 84 blok header batch `INSERT INTO wilayah_kodepos(kode,kodepos)` dan `VALUES`, **serta pernyataan penutup di akhir file** (`ALTER TABLE wilayah_kodepos ENABLE KEYS;`, `SET FOREIGN_KEY_CHECKS=1;`, `COMMIT;`).
2. Konversi setiap tuple `('kode', 'kodepos'),` atau `('kode', 'kodepos');` menjadi baris CSV `"kode", "kodepos"` (atau `"kode","kodepos"` tanpa spasi).
3. Tambahkan header `kode_wilayah, kode_pos` di baris pertama (atau `kode_wilayah,kode_pos`).

## Checklist Validasi CSV

- [ ] **Jumlah baris tepat:**
  - `source/wilayah.csv`: **91.599** baris data (+ 1 baris header = 91.600 baris).
  - `source/wilayah_kodepos.csv`: **83.762** baris data (+ 1 baris header = 83.763 baris).
  - `source/countries.csv`: **250** baris data (+ 1 baris header = 251 baris).
  - `source/states.csv`: **5.327** baris data (+ 1 baris header = 5.328 baris; **3.895** baris *top-level* tanpa `parent_id`).
  - `source/counties.csv`: **15.203** baris data (+ 1 baris header = 15.204 baris; **11.637** baris valid dengan `parent_id` kosong dan `state_id` ada di `data/provinsi_luar.csv`).
- [ ] **Bersih dari sintaks SQL:** Tidak ada sisa keyword atau statement SQL (`DROP`, `CREATE`, `INSERT`, `VALUES`, `ALTER TABLE`, `SET`, `START TRANSACTION`, `COMMIT`, maupun komentar `--`).
- [ ] **Escaping dan quoting benar:** Tidak ada *double apostrophe* (`''`) tersisa pada `wilayah.csv`, dan seluruh nilai teks (terutama yang mengandung koma) terbungkus tanda petik ganda `"..."`.
- [ ] **Konsistensi format & encoding:** Disarankan menggunakan UTF-8 tanpa BOM serta menyeragamkan spasi setelah koma (pada header maupun baris data) sesuai kebutuhan parser CSV yang digunakan.
