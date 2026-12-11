# Aşama 1 sonrası bekleyen işler

Aşama 1'in görev ve son denetimlerinde bulunan, bilerek sonraya bırakılan
konular. Hiçbiri mevcut işlevi bozmuyor; çoğu yayın öncesi cilalama.

## Yayın öncesi (herkese açmadan önce)

- **Relay kötüye kullanım koruması:** biçimce geçerli ama var olmayan cihaz
  kimlikleri boş Durable Object yaratıyor → başarısız kimlik doğrulamaya hız
  sınırı ekle. `CF-Connecting-IP` yoksa tek ortak "unknown" kovası kullanılıyor.
- **Alan adı + kod imzalama + OAuth** (tasarım belgesi §7–§8, Aşama 3).
- **`-race` testi:** CGO/gcc olmadığı için yarış dedektörü hiç çalışmadı; CI'da
  `go test -race ./...` koşulmalı.
- **Hata mesajları:** işletim sistemi hataları AI'a sistem dilinde gidiyor
  ("Sistem belirtilen dosyayı bulamıyor."); yaygın olanları İngilizceye eşle.

## Kullanıcı deneyimi

- Okunamayan ayar dosyası kenara alınırken `relay_url` kayboluyor (yalnızca
  config'te relay adresi tutan kullanıcıyı etkiler).
- Yeniden kayıt bildirimi yalnızca bellekte; tepside görünmüyor, yeniden
  başlatınca kayboluyor.
- Tepsi hataları sessiz (kopyalama, anahtar yenileme, otomatik başlatma).
- İkinci kez `mpc.exe` açılınca sessizce kapanıyor; kontrol panelini açmalı.
- İlk açılışta onay beklerken durum "Bağlanıyor…" görünüyor.
- Kontrol sayfası: `/api/state` onaydan önce de anahtarı döndürüyor; durum
  satırında `aria-live` yok; adres çubuğunda token kalıyor.

## Araçlar

- PowerShell `-Command` yerel çıkış kodlarını 1'e çeviriyor (açıklamada
  `exit N` önerisi var; sarmalayıcı ile gerçek kod korunabilir).
- UTF-16LE (PowerShell 5.1 `>` çıktısı) ve cp1254 dosyaları base64 dönüyor;
  BOM/UTF-16 algılanıp UTF-8'e çevrilmeli.
- Büyük/küçük harf farkıyla yeniden adlandırma (`a.txt` → `A.txt`)
  "aynı yol" diye reddediliyor.
- `EditFile` atomik değil (geçici dosya + rename yapılmalı).
- Silme koruması sembolik bağlantı/junction çözmüyor.
- `SearchFiles` kök klasörün kendisini de döndürüyor; 1 MiB'tan uzun satır
  o dosyanın taramasını bitiriyor.
- Komut çıktısı sınırı UTF-8 karakterin ortasından kesebiliyor.

## Relay ve tünel

- Gövde okunmadan önce soket seçiliyor (değiştirme yarışında 502).
- Kısmi gönderim hatasında `cancel` gönderilmiyor; 10 MiB'lık istek için tüm
  çerçeveler önceden üretiliyor (~13 MiB tepe).
- Uygulamadan gelen `data` çerçevelerinin boyutu denetlenmiyor; `head`'den
  önce gelen `data` sessizce düşüyor.
- Üst seviye 500 cevaplarında CORS başlıkları yok.
- Uygulama tarafı: `//x` yolları `url.Parse` ile ayrıştırılıyor; çözülemeyen
  çerçeve cevapsız kalıyor; `Run` dönerken işleyicileri beklemiyor; günlük
  (log) yok; keepalive için test yok ve duvar saati kullanıyor.

## Testler

- Zaman aşımı testleri süreçlerin gerçekten öldüğünü doğrulamıyor; çıktı
  sınırı testi ~35 sn sürüyor.
- Geçersiz/yabancı/çift çerçeveler için relay testleri eksik.
- Linux/macOS derlemesi için build etiketleri/saplamalar yok (Aşama 3).
