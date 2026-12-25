# Wilayah Indonesia Ekstraktor

Repositori ini berisi data wilayah administrasi pemerintahan Indonesia dan pemetaan kode pos yang bersumber dari dump SQL (`wilayah.sql` dan `wilayah_kodepos.sql`), lalu dikonversi menjadi berkas CSV (`wilayah.csv` dan `wilayah_kodepos.csv`) agar lebih mudah diekstrak dan diolah.

## Sumber Data & Lisensi

Seluruh data pada proyek ini bersumber dari repositori milik **Cahya DSN (`cahyadsn`)** yang dirilis di bawah **MIT License**:

- [cahyadsn/wilayah](https://github.com/cahyadsn/wilayah) (`db/wilayah.sql`) — Kode dan data wilayah administrasi pemerintahan Indonesia (provinsi, kabupaten/kota, kecamatan, hingga desa/kelurahan).
- [cahyadsn/wilayah_kodepos](https://github.com/cahyadsn/wilayah_kodepos) (`db/wilayah_kodepos.sql`) — Pemetaan kode pos 5 digit terhadap kode wilayah level 4 (desa/kelurahan).

> **Catatan versi regulasi:** Snapshot file SQL pada repositori ini mengacu pada **Kepmendagri No. 300.2.2-2138 Tahun 2025**. Repositori hulu [cahyadsn/wilayah](https://github.com/cahyadsn/wilayah) sudah memiliki revisi lebih baru (seperti Kepmendagri No. 300.2.2-2430 Tahun 2025).

## Daftar File & Ringkasan Data

| File | Format | Kolom / Pemetaan | Jumlah Data | Keterangan |
| :--- | :--- | :--- | ---: | :--- |
| `wilayah.sql` | SQL | `kode`, `nama` | 91.599 | 38 blok `INSERT` (satu blok per provinsi) |
| `wilayah.csv` | CSV | `kode_wilayah`, `nama` | 91.599 | Hasil konversi `wilayah.sql` (+ 1 baris header = 91.600 baris) |
| `wilayah_kodepos.sql` | SQL | `kode`, `kodepos` | 83.762 | 84 blok batch `INSERT` (per 1.000 baris) |
| `wilayah_kodepos.csv` | CSV | `kode_wilayah`, `kode_pos` | 83.762 | Hasil konversi `wilayah_kodepos.sql` (+ 1 baris header) |

### Hierarki Level Wilayah (`wilayah`)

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
  - `wilayah.csv`: **91.599** baris data (+ 1 baris header = 91.600 baris).
  - `wilayah_kodepos.csv`: **83.762** baris data (+ 1 baris header = 83.763 baris).
- [ ] **Bersih dari sintaks SQL:** Tidak ada sisa keyword atau statement SQL (`DROP`, `CREATE`, `INSERT`, `VALUES`, `ALTER TABLE`, `SET`, `START TRANSACTION`, `COMMIT`, maupun komentar `--`).
- [ ] **Escaping dan quoting benar:** Tidak ada *double apostrophe* (`''`) tersisa pada `wilayah.csv`, dan seluruh nilai teks (terutama yang mengandung koma) terbungkus tanda petik ganda `"..."`.
- [ ] **Konsistensi format & encoding:** Disarankan menggunakan UTF-8 tanpa BOM serta menyeragamkan spasi setelah koma (pada header maupun baris data) sesuai kebutuhan parser CSV yang digunakan.
