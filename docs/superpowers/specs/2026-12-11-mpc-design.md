# Mpc — Tasarım Belgesi

Tarih: 2026-12-11 · Durum: Taslak (onay bekliyor)

## 1. Amaç ve neden

Bugün bir AI'ın bilgisayardaki dosyalarla çalışabilmesi için kişinin PC'sine
bir AI programı (CLI, masaüstü uygulaması) kurması gerekiyor. Birçok kişi
bunu yapamıyor ya da istemiyor; tarayıcıda sevdiği AI'ı (Claude.ai, ChatGPT,
Venice vb.) kullanmak istiyor.

Mpc, **PC'yi bir API'ye dönüştürür**: kullanıcı küçük bir uygulamayı açar,
bir **adres** ve **API key** alır, bunları kullandığı AI'a verir. AI artık o
PC'de dosya okuyabilir, oluşturabilir, düzenleyebilir ve komut çalıştırabilir.
Fikir, kurulu bir AI aracının (ör. Claude Code) PC'de yapabildiklerini
**herhangi bir AI'a** açmaktır.

Herkesin kullanabileceği bir ürün olarak düşünülmüştür.

## 2. Hedefler, hedef olmayanlar, anti-hedefler

**Hedefler**
- Tek bir `.exe`; **yönetici izni istemez**, kurulum sihirbazı yok.
- Uygulama açılınca kalıcı bir adres + API key gösterir.
- AI, kullanıcının hesabının erişebildiği **her şeye** erişebilir
  (dosyalar ve komutlar) — kullanıcı kararı.
- Modem/güvenlik duvarı ayarı gerektirmez.
- MCP destekleyen her AI ve adres + key ile API çağırabilen her AI ile çalışır.

**Hedef olmayanlar (bu sürümde)**
- Yönetici yetkisi gerektiren hiçbir işlem (bkz. §6).
- Kullanıcı hesapları / web paneli.
- Dış servis çağıramayan AI sohbetleri (Venice web vb.) — Aşama 2.
- macOS / Linux — Aşama 3 (Go sayesinde sonra kolay).

**Anti-hedefler (çalışsa bile başarısızlık sayılır)**
- Relay sunucusunun kullanıcı dosyalarını veya istek/cevap içeriklerini
  saklaması ya da loglaması. (Not: AI servisleri relay'e HTTPS ile
  bağlandığı için relay içeriği **aktarırken** görür; uçtan uca şifreleme bu
  mimaride mümkün değildir. Taahhüt: saklamamak ve loglamamak.)
- Uygulamanın yönetici izni istemesi.
- Adresin her açılışta değişmesi.
- Kullanıcının, AI'ın PC'de ne yaptığını göremiyor olması.

## 3. Değerlendirilen yaklaşımlar

| Yaklaşım | Artı | Eksi | Karar |
|---|---|---|---|
| Web köprüsü (tarayıcı sekmesi + File System Access API) | Kurulum yok | Sadece seçilen tek klasör; sekme açık kalmalı; "PC'ye bağlanmak" değil | **Reddedildi** — kullanıcı tüm PC'ye erişim istiyor |
| **Masaüstü uygulaması (daemon) + relay** | Tüm PC, arka planda, tarayıcıdan bağımsız | Bir dosyayı indirip açmak gerekiyor | **Seçildi** |
| Tarayıcı eklentisi | Dış servis çağıramayan AI'larla da çalışır | Site değişince kırılır | **Aşama 2** |

Köprü için:

| Seçenek | Karar |
|---|---|
| Hazır tünel (ngrok, Cloudflare quick tunnel) | Reddedildi — adres değişiyor, limitler, üçüncü tarafa bağımlılık |
| **Kendi relay sunucumuz** | **Seçildi** (kullanıcı kararı) |
| Köprüsüz, sadece localhost | Reddedildi — tarayıcıdaki AI'lar ulaşamaz |

PC'ye dışarıdan doğrudan bağlanmak mümkün değil: modem port yönlendirmesi
gerekir ve Windows Güvenlik Duvarı'nda gelen bağlantıya izin vermek yönetici
izni ister. Bu yüzden **PC relay'e kendisi bağlanır** (giden bağlantı), AI
istekleri bu açık hat üzerinden PC'ye ulaşır.

## 4. Mimari

```
 AI servisi (Claude.ai, ChatGPT, Cursor, GPT Actions…)
        │  HTTPS  (adres + API key)
        ▼
 ┌──────────────────────────────┐
 │ Relay (Cloudflare Worker)     │  API key'i doğrular, isteği cihaza iletir.
 │  └ Cihaz başına Durable Object│  İçerik saklamaz.
 └──────────────┬───────────────┘
                │  WebSocket (PC'nin açtığı giden bağlantı)
                ▼
 ┌──────────────────────────────┐
 │ Mpc uygulaması (mpc.exe, Go)  │  MCP + REST sunucusu, araçlar,
 │  sistem tepsisinde daemon     │  işlem günlüğü, duraklatma
 └──────────────────────────────┘
```

### 4.0 Relay'i kim işletir

**Herkes kendi relay'ini işletir** (karar: 2026-12-14). Ortak bir relay
yoktur; Mpc'yi kullanmak isteyen her kullanıcı relay'i kendi Cloudflare
hesabında yayına alır (ücretsiz plan yeterli, README'deki adımlar).

Neden: ortak bir relay, proje sahibine maliyet, kötüye kullanım (relay genel
bir HTTP tüneli olduğu için örneğin oltalama sayfası yayınlamak), hesap askıya
alınma riski ve "herkesin trafiği tek kişinin sunucusundan geçer" güven sorunu
yükler. Kendi relay'ini kuran kullanıcı yalnızca kendine güvenir. Bedeli:
kurulum teknik bir adım içerir (Cloudflare hesabı + `wrangler deploy`).

- `mpc.exe` içinde gömülü relay adresi **yoktur**. Adres yoksa kontrol sayfası
  onaydan sonra relay adresini sorar; uygulama kaydetmeden önce adresin bir
  Mpc relay'i olduğunu (`GET /` → `Mpc relay`) denetler. Adres
  `config.json`'da `relay_url` olarak tutulur; `MPC_RELAY_URL` ortam
  değişkeni önceliklidir.
- Geliştirmede yerel `wrangler dev` kullanılır.
- `POST /v1/devices` internete açık olduğundan IP başına hız sınırı uygulanır;
  her cihaz kendi Durable Object'inde izole çalışır.
- Maliyet: Durable Object **WebSocket Hibernation API** ile tasarlanır —
  boştaki bağlantılar süre ücreti doğurmaz. Uygulamanın kalp atışı,
  DO'yu uyandırmayan otomatik ping/pong cevabıyla karşılanır.

### 4.1 Relay = kimlik doğrulayan HTTP tüneli

Relay MCP'yi **anlamaz**; HTTP isteklerini olduğu gibi cihaza taşır, cevabı
(akış halinde de olabilir) geri taşır. MCP ve REST mantığının tamamı
uygulamada yaşar. Böylece araç eklemek/değiştirmek relay'e dokunmadan olur.

Uç noktalar:
- `POST /v1/devices` — yeni cihaz kaydı. Döner: `device_id`, `device_secret`
  (uygulama ↔ relay), `api_key` (AI ↔ relay). Hız sınırlı.
- `GET /v1/devices/{id}/connect` — uygulamanın WebSocket bağlantısı,
  `device_secret` ile.
- `POST /v1/devices/{id}/rotate-key` — API key yenileme (`device_secret` ile).
- AI tarafı, iki kimlik doğrulama biçimi:
  - **Header:** `https://<relay>/d/{device_id}/…` + `Authorization: Bearer <api_key>`
  - **Gizli adres:** `https://<relay>/k/<api_key>/…` (header girilemeyen
    connector'lar için; key adrese gömülü)
- API key biçimi: `mpc_<device_id>_<rastgele 32+ bayt>`; relay cihazı
  key'den bulur, sadece key'in hash'ini saklar.
- Cihaz çevrimdışıysa: `503` + açıklayıcı JSON hata ("PC çevrimdışı").
- Gövde sınırı (ör. 10 MB), hız sınırı, istek zaman aşımı.
- **Gövdeler loglanmaz, saklanmaz.**

### 4.2 Uygulama (`mpc.exe`)

- Dil: **Go**, tek statik `.exe`, CGO yok.
- İlk açılış: relay'e kayıt olur, bilgileri
  `%APPDATA%\Mpc\config.json`'a yazar; gizli değerler **Windows DPAPI** ile
  şifrelenir (kullanıcıya özel, yönetici izni gerektirmez).
- İlk açılışta bir bilgilendirme: "AI bu PC'de sizin yapabildiğiniz her şeyi
  yapabilecek." Kullanıcı onaylar.
- Relay'e WebSocket ile bağlanır; kopunca üstel geri çekilme ile yeniden
  bağlanır; kalp atışı (heartbeat).
- Sistem tepsisi menüsü: durum (bağlı/çevrimdışı/duraklatıldı), **adresi
  kopyala**, **API key'i kopyala**, **duraklat / devam et**, **işlem
  günlüğünü aç**, **key'i yenile**, **Windows ile başlat** (aç/kapa), çıkış.
- Otomatik başlatma: `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`.
- İşlem günlüğü: `%APPDATA%\Mpc\logs\` altında JSONL; her araç çağrısı
  (zaman, araç, yol/komut, sonuç durumu). İçerik değil, özet.
- **Günlük ekranı:** "İşlem günlüğünü aç", uygulamanın yalnızca
  `127.0.0.1`'de sunduğu küçük bir yerel web sayfasını uygulamanın kendi
  penceresinde (WebView2, CGO'suz `go-webview2`; WebView2 yoksa varsayılan tarayıcıda)
  açar: okunaklı, canlı güncellenen işlem listesi + durum + adres/key
  kopyalama; teknik olmayan kullanıcı için okunur. Tepsi simgesi durumu renkle gösterir
  (bağlı / çevrimdışı / duraklatıldı).

### 4.3 AI'a sunulan arayüzler

Uygulama aynı araçları iki biçimde sunar:
- **MCP** (Streamable HTTP) — `/mcp`. Claude, ChatGPT connector'ları,
  Cursor ve MCP destekleyen her istemci.
- **REST + OpenAPI** — `/api/…` ve `/openapi.json`. GPT Actions ve
  adres + key ile API çağırabilen diğer AI'lar.

### 4.4 Araçlar

| Araç | İş |
|---|---|
| `list_dir` | Klasör içeriği (ad, tür, boyut, tarih) |
| `read_file` | Metin dosyası okuma (satır aralığı ile); ikili dosyada sınırlı base64 |
| `write_file` | Dosya oluşturma / üzerine yazma (ara klasörleri oluşturur) |
| `edit_file` | Dosyada metin bul-değiştir |
| `create_dir` | Klasör oluşturma |
| `move` / `copy` | Taşıma, yeniden adlandırma, kopyalama |
| `delete` | Dosya/klasör silme |
| `file_info` | Boyut, tarihler, tür |
| `search_files` | Ada/desene göre dosya arama |
| `search_content` | Dosya içeriğinde metin arama |
| `run_command` | PowerShell/cmd komutu; çalışma klasörü, zaman aşımı (varsayılan 60 sn), çıktı sınırı |
| `system_info` | İşletim sistemi, kullanıcı, sürücüler, ana klasörler |

Yollar: mutlak Windows yolları; `~` kullanıcı klasörüne açılır.

## 5. Güvenlik

Kullanıcı kararı: **tam erişim, işlem başına onay yok.** Aşağıdakiler bu
kararı kısıtlamaz; kullanıcıya görünürlük ve kontrol verir:

- API key uzun ve rastgele; tek tıkla yenilenebilir (eskisi anında geçersiz).
- `device_secret` ve `api_key` ayrı: AI'a verilen key ile uygulamanın relay
  bağlantısı ele geçirilemez.
- **Duraklat** düğmesi: tüm istekler anında reddedilir.
- Yerel işlem günlüğü: AI'ın her yaptığı görülebilir.
- Relay yalnızca TLS; içerik saklamaz; sadece key hash'leri tutar.

Kabul edilen riskler (belgelenir, kullanıcıya ilk açılışta anlatılır):
- **Key sızıntısı:** key'i ele geçiren, PC'ye tam erişim kazanır → key yenileme.
- **Prompt injection:** AI'ın okuduğu bir dosya/web sayfası onu zararlı bir
  işleme yönlendirebilir → günlük + duraklatma; ileride isteğe bağlı onay modu.

## 6. Yetki sınırları: yönetici izni olmadan (kullanıcı notu)

Uygulama yönetici izni istemez; Windows'ta **sıradan kullanıcı** olarak
çalışır. Bunun sonucu olarak AI'ın erişimi, o kullanıcının hesabının
erişebildiği her şeyle sınırlıdır.

**Yapabilir:** kullanıcının kendi dosyaları (Masaüstü, Belgeler, İndirilenler,
diğer sürücüler vb.), kullanıcı adına program/komut çalıştırma, Windows
açılışında otomatik başlama (kullanıcı başlangıç ayarı ile).

**Yapamaz:** `Windows` ve `Program Files` gibi sistem klasörlerine yazmak,
başka kullanıcıların dosyalarına erişmek, sistem servisi kurmak.

> Bu sınırlar bir eksik değil, iyi bir güvenlik çizgisidir.

## 7. Kısıtlar

- Windows 10/11, yönetici izni yok — hem kullanıcı hem geliştirme ortamı
  için (Go, kullanıcı klasörüne zip olarak kurulur).
- Relay Cloudflare'de; her kullanıcı kendi Cloudflare hesabında yayına alır
  (bkz. §4.0). Geliştirme `wrangler dev` ile yerelde yapılır.
- İmzasız `.exe` SmartScreen uyarısı verir; uzaktan erişim araçları
  antivirüslere şüpheli görünebilir → herkese dağıtımdan önce **kod imzalama
  sertifikası** (Aşama 3).
- **Doğrulanacak:** Claude.ai ve ChatGPT connector'larının hangi kimlik
  doğrulama biçimlerini kabul ettiği. Statik Bearer header girilemiyorsa
  "gizli adres" biçimi (key adreste) kullanılır; OAuth Aşama 3'te.

## 8. Yol haritası

1. **Aşama 1 — Çekirdek:** `mpc.exe` (Windows) + relay + MCP/REST araçları.
   Claude.ai, ChatGPT ve MCP istemcileriyle uçtan uca çalışır.
2. **Aşama 2 — Tarayıcı eklentisi:** dış servis çağıramayan AI sohbetleri
   (Venice vb.) için; sohbetteki araç çağrısını yakalayıp relay'e iletir.
3. **Aşama 3 — Yayına hazırlık:** OAuth, kod imzalama, isteğe bağlı onay
   modu, hesap/panel, macOS/Linux.

## 9. Depo yapısı

```
/agent   Go modülü — mpc.exe
/relay   TypeScript — Cloudflare Worker + Durable Objects
/docs    Belgeler
```

## 10. Uygulayıcıya bırakılanlar

Kütüphane seçimleri (tepsi, MCP Go SDK, WebSocket), tünel çerçeve biçimi
(HTTP isteğini WebSocket üzerinden taşıma protokolü), yeniden bağlanma
süreleri, günlük biçimi ayrıntıları, çıktı/boyut sınırlarının kesin değerleri.
