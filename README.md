<div align="center">
  <img src="assets/banner.webp" alt="agentphone — AgentPhone signup automation on browser-use cloud browsers" width="100%">
</div>

<br>

<h3 align="center">Satu perintah. Akun AgentPhone jadi — nomor aktif, API key siap pakai.</h3>

<p align="center">
  Login Google → onboarding → nomor US/CA → API key<br>
  <sub>dijalankan di browser cloud lewat Chrome DevTools Protocol</sub>
</p>

<div align="center">

<br>

[![Go](https://img.shields.io/badge/Go-1.22-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)
[![Dependencies](https://img.shields.io/badge/deps-websocket%20only-22c55e?style=flat-square)](go.mod)
[![Tests](https://img.shields.io/badge/tests-7%20packages%20passing-22c55e?style=flat-square)](#pengujian)
[![Verified](https://img.shields.io/badge/verified-live-2dd4bf?style=flat-square)](#bukti-live)

<sub><a href="#cara-pemakaian">Cara pemakaian</a> · <a href="#batch--proxy">Batch & proxy</a> · <a href="#konfigurasi">Konfigurasi</a> · <a href="#arsitektur">Arsitektur</a> · <a href="#batasan">Batasan</a></sub>

</div>

---

## Cara pemakaian

### 1 · Siapkan

```bash
git clone https://github.com/damironn/agentphone && cd agentphone
cp .env.example .env                  # isi BROWSER_USE_API_KEY (dibaca otomatis)
cp accounts.example.txt accounts.txt  # isi email|password
make build
```

`accounts.txt` — satu akun per baris:

```text
nama@domain.com|password
lain@domain.com|p@ss|dengan|pipe      # hanya "|" pertama yang jadi pemisah
```

> Keduanya git-ignored. Jangan pernah commit.

### 2 · Cek dulu (gratis)

```bash
./bin/agentphone doctor
```

Membuat **satu** browser probe, memverifikasi key + koneksi, lalu langsung menghapusnya. Ini memastikan masalah kredensial ketahuan sebelum antrian panjang jalan.

```text
[ok  ] api key                bu_us_3Oo…Q6fs
[ok  ] session timeout        60 min (cap 240)
[ok  ] accounts               1 in accounts.txt
[ok  ] browser-use api        active …            probe session stopped: 8d59…
```

### 3 · Latihan tanpa biaya

```bash
./bin/agentphone run --dry-run
```

Mem-parse akun dan menampilkan proxy per akun **tanpa** membuka browser. Cara termurah memastikan sisanya sudah benar.

### 4 · Jalan sungguhan

```bash
./bin/agentphone run                    # default: 2 worker, country US
./bin/agentphone run --workers 1        # satu-satu: paling mudah diawasi
```

Log mengikuti setiap langkah:

```text
13:37:47 → landing          → google_auth      → google_email
13:37:50 → google_password  → google_consent   → oauth_callback
13:37:54 → onboarding_form  → number_provisioning  → demo_screen  → api_key
13:38:13 ✓ akun@domain.com  number=+1…  key=sk_live_…9EV0
```

Kalau gagal, langkahnya disebut plus URL terakhir:

```text
✗ akun@domain.com at google_password: password field never appeared
  (url=…/challenge/pwd) state={"inputs":[…],"text":"…"}
```

### 5 · Lihat hasilnya

```bash
./bin/agentphone browsers                     # tabel semua sesi + hasil
./bin/agentphone browsers --stop <session-id> # hentikan sesi yang masih hidup
cat out/results.jsonl | jq                    # ledger mentah
```

| Perintah | Guna | Butuh akun |
|:---|:---|:---:|
| `doctor` | validasi config + koneksi | tidak |
| `run --dry-run` | cek tanpa browser | tidak |
| `run` | bikin akun | ya |
| `browsers` | lihat riwayat sesi | tidak |
| `messages --number` | baca pesan masuk nomor itu | tidak |
| `messages --watch` | polling pesan baru | tidak |
| `browsers --stop ID` | hentikan sesi | tidak |

Semua perintah punya `--help` (exit 0).

### Baca pesan masuk

Pesan diambil **per nomor**, bukan per akun — nomor adalah hal yang kamu tahu ("SMS masuk ke nomor mana?").

```bash
./bin/agentphone messages --number +14155550199              # sekali baca
./bin/agentphone messages --number +1 (336) 310-8271         # format bebas
./bin/agentphone messages --number +14155550199 --watch 5s   # polling pesan baru
./bin/agentphone messages --number +14155550199 --watch 5s --follow   # riwayat + stream
```

**Polling (`--watch`)** — mencetak **hanya pesan baru**, sekali per `id`. Pesan yang sudah ada saat mulai dianggap sudah ditangani, kecuali pakai `--follow`. Ctrl-C berhenti rapi; error jaringan tidak mematikan watch (hanya dilaporkan), tapi key ditolak (`401`) langsung berhenti.

Kenapa polling dulu, bukan webhook: pesan masuk sudah bisa dibaca, `id` stabil untuk dedupe, dan tidak perlu hosting endpoint yang aman. Biaya: satu request per interval per nomor.

```text
number : +14155550199  (active, sms)
account: someone@yourdomain.com
id     : cmxxxxxxxxxxxxxxxxxxxxxx
agent  : cmyyyyyyyyyyyyyyyyyyyyyy

1 message(s), newest first:

[IN  ] 2026-12-20T06:20:11Z ← +15550001111 (sms)
    Your code is 123456
```

Cara kerjanya: nomor dinormalisasi (`.`, `-`, spasi, kurung, nomor ganda dari UI — semuanya aman), lalu dicocokkan ke `numberId` lewat API key yang tersimpan. `results.jsonl` menyimpan `numberId` + `agentId` saat run, jadi biasanya tanpa pencarian ulang.

<details>
<summary>Kalau nomornya tidak ada di ledger</summary>

Tool mencoba semua key tersimpan dan memberi tahu kalau nomornya bukan milik akun mana pun:

```text
number +19999999999 is not in out/results.jsonl
trying 3 stored key(s)…
resolve number: +19999999999 not found among accounts (+14155550199)
```

</details>

---

## Alur yang dijalankan

Setiap langkah **memverifikasi hasilnya**, bukan sekadar mengklik.

| Langkah | Yang terjadi |
|:---|:---|
| `landing` | buka `/login?mode=signup` |
| `google_auth` | klik *Continue with Google* |
| `google_email` | isi `#identifierId` → Next |
| `google_password` | isi `#Passwd` (hanya yang **terlihat**) → Next |
| `google_consent` | sapu halaman Google: ToS *"I understand"*, consent, speedbump |
| `oauth_callback` | tunggu `/auth/exchange-code` selesai, bukan cuma URL berubah |
| `onboarding_form` | 4 dropdown, tiap pilihan diverifikasi, submit diblokir kalau ada yang kosong |
| `number_provisioning` | pilih **US/Canada**, verifikasi kartu aktif, beli nomor |
| `demo_screen` | skip ke dashboard |
| `api_key` | Settings → **New Key** → baca nilai sekali-tampil |

---

## Batch & proxy

### Batch

```bash
./bin/agentphone run --workers 5
```

| Perilaku | Detail |
|:---|:---|
| **Resume** | akun `ok:true` dilewati, jadi re-run cuma mengulang yang gagal |
| **Anti-hilang** | tiap akun ditulis ke `results.jsonl` begitu selesai |
| **Isolasi** | satu browser per akun, state tidak bercampur |
| **Batas konkuren** | ditentukan plan browser-use; lewat batas → `429`, akun dicatat gagal |

### Proxy

browser-use memberi proxy rotasi per sesi, berbayar per **byte** (bukan gratis). Terukur: satu sesi login penuh ≈ **3.8 MB / $0.0187** proxy vs **$0.0003** browser.

```bash
./bin/agentphone run --proxy-pool us,ca,uk,id,de,nl   # region berbeda per akun
./bin/agentphone run --proxy-pool uk --proxy-rotate=false  # semua sticky
BU_PROXY_COUNTRY=none ./bin/agentphone run            # tanpa proxy
```

| `us` | `ca` | `uk` | `id` | `de` | `nl` |
|:---|:---|:---|:---|:---|:---|
| America/New_York | America/Toronto | Europe/London | Asia/Jakarta | Europe/Berlin | Europe/Amsterdam |

Kode validasi terhadap enum API **sebelum** sesi dibuat — salah ketik gagal cepat (exit 2).

> **IP sudah berotasi sendiri** tiap sesi. `--proxy-pool` mengubah **region**, bukan membuat IP baru.

---

## Output

`out/results.jsonl` — satu baris per akun:

```json
{"email":"akun@domain.com","ok":true,"step":"done",
 "phoneNumber":"+1 (251) 216-2386",
 "numberId":"cmxxxxxxxxxxxxxxxxxxxxxx",
 "agentId":"cmyyyyyyyyyyyyyyyyyyyyyy",
 "apiKeyPreview":"sk_live_…9EV0","proxyCountry":"us","durationMs":26324}
```

`numberId` + `agentId` diisi saat run (diresolusi lewat API key), jadi `messages --number` tidak perlu mencari ulang.

`out/secrets/api-keys.jsonl` — key penuh, **0600**, direktori **0700**.

Key tidak pernah masuk ledger karena `results.jsonl` adalah file yang biasa dibagikan. Kalau key gagal ditangkap, run **gagal** di `api_key` — bukan sukses dengan key kosong.

<details>
<summary>Cek permission & isi</summary>

```bash
ls -l out/results.jsonl out/secrets/api-keys.jsonl
# -rw-r--r-- results.jsonl   -rw------- api-keys.jsonl

# lihat status nomor pakai key (tanpa mencetak key)
KEY=$(jq -r .apiKey out/secrets/api-keys.jsonl | tail -1)
curl -s -H "Authorization: Bearer $KEY" https://api.agentphone.ai/v1/numbers
```

</details>

---

## Konfigurasi

Lihat [`.env.example`](.env.example). Yang mempengaruhi biaya atau perilaku:

| Variabel | Default | Keterangan |
|:---|:---|:---|
| `BROWSER_USE_API_KEY` | — | wajib |
| `AP_WORKERS` | `2` | browser paralel |
| `BU_PROXY_POOL` | — | `us,ca,uk,id,de,nl` |
| `BU_PROXY_ROTATE` | `true` | satu region per akun |
| `BU_TIMEOUT_MIN` | `30` | batas sesi 240 |
| `AGENTPHONE_COUNTRY` | `US` | hanya `US`/`CA` yang ditawarkan |
| `AGENTPHONE_API_KEY` | `true` | buat key di Settings |
| `AGENTPHONE_DEMO` | `skip` | `skip` atau `call_in` |
| `AP_RESUME` | `true` | lewati akun yang sukses |

`.env` dibaca otomatis oleh setiap perintah (`run`, `doctor`, `messages`). Urutan prioritas:

```
flag CLI  >  environment variable  >  .env  >  default
```

Variabel kosong diabaikan, jadi meng-export `BROWSER_USE_API_KEY=` tidak akan menimpa nilai di `.env`. Pakai `AP_ENV_FILE` untuk menunjuk file lain. Flag CLI menimpa semuanya, mis. `--workers 5 --country CA --api-key=false`.

---

## Arsitektur

```
cmd/agentphone/               main
internal/
├── config/                   env, akun, opsi onboarding, pool proxy
├── platform/browseruse/      REST v4 (create/get/stop) + suite httptest
├── agent/
│   ├── cdp/                  WebSocket, attach target, helper page
│   └── flow/                 step machine, helper DOM, tes fake-browser
├── runner/                   worker pool, siklus hidup sesi
├── storage/                  ledger JSONL + secrets 0600
└── cli/                      run · browsers · doctor
```

Dua keputusan yang menentukan:

1. **CDP URL dari browser-use adalah `https://`, bukan `ws://`.** Scheme ditulis ulang, dan target page di-attach sebagai flattened session — endpoint-nya browser-level, dial langsung tidak akan pernah jalan.
2. **Flow adalah step machine.** Kegagalan mencatat langkah + URL, jadi triage terarah, bukan tebak-tebakan.

---

## Pengujian

```bash
make test && make vet
```

| Yang dijamin | Caranya |
|:---|:---|
| Urutan langkah benar | Google sebelum provisioning |
| Password hilang gagal di langkahnya | fake browser |
| 4 pertanyaan onboarding terisi | form kosong tidak pernah tersubmit |
| `US`/`CA` benar, `ID`/`GB`/kosong ditolak | tabel kasus |
| Key tertangkap / hilang = gagal | fake browser |
| Key tidak bocor ke ledger & log | tes storage |
| Rotasi proxy memetakan akun | tes config |
| Helper JS benar-benar ada | dieksekusi di Node |

---

## Bukti live

Semua di bawah dijalankan sungguhan, bukan simulasi:

| Bukti | Hasil |
|:---|:---|
| Login Google → dashboard | ✅ termasuk ToS speedbump Workspace |
| Onboarding 4 pertanyaan | ✅ terisi & terverifikasi |
| Nomor US | ✅ `active`, `type: sms` |
| API key | ✅ `GET /auth/me` → 200, nomor terdaftar |
| Proxy 6 negara | ✅ IP + timezone sesuai |
| Rotasi per akun | ✅ akun berbeda → region berbeda |

---

## Batasan

- **Otomasi UI, bukan API resmi.** Kalau AgentPhone mengganti label/tombol, langkah terkait gagal `element not found` — perbaikannya satu string di [`runner.go`](internal/agent/flow/runner.go).
- **Login Google tidak bisa disimulasikan.** Verifikasi perangkat atau 2FA bisa muncul kapan saja; selama sesi hidup pakai `liveUrl` di `results.jsonl`. Proxy tidak menolong kalau Google memblokir.
- **Nomor $3/bulan**, kredit awal $5. Saldo habis → pembelian gagal.
- **`outboundSms: registration_required`** — nomor baru bisa *menerima* SMS; *mengirim* butuh registrasi 10DLC.
- **Proxy berbayar per byte.** Rotasi lebih banyak trafik ≈ lebih mahal, meski nominalnya kecil.

<br>

<div align="center">
<sub>Dibangun untuk dipakai, diukur, dan diperbaiki.</sub>
</div>
