# Mpc

Mpc, Windows PC'nizi bir API'ye dönüştüren küçük bir uygulamadır. `mpc.exe`
sistem tepsisinde çalışır; size kalıcı bir **adres** ve bir **API key** verir.
Bunları kullandığınız AI'a (Claude.ai, ChatGPT, Cursor, GPT Actions vb.) verirsiniz;
AI de o PC'de dosya okuyabilir, oluşturabilir, düzenleyebilir ve komut çalıştırabilir.

Mimari: `AI servisi --HTTPS--> Relay (Cloudflare Worker + Durable Object) <--WebSocket-- mpc.exe`.
PC relay'e kendisi bağlanır (giden bağlantı); modem veya güvenlik duvarı ayarı gerekmez.
Relay içerik saklamaz ve loglamaz; yalnızca key'lerin SHA-256 özetlerini tutar.

Depo yapısı: `agent/` (Go, `mpc.exe`), `relay/` (TypeScript, Cloudflare Worker),
`scripts/` (derleme ve uçtan uca test), `docs/` (tasarım belgesi).

## Gereksinimler

- Windows 10/11 x64 (yönetici izni gerekmez)
- Go (uygulamayı derlemek için; kullanıcı klasörüne zip olarak kurulabilir)
- Node.js 22.19 veya üstü (relay, `wrangler dev` ve testler için)

## Relay'i yerelde çalıştırma

```powershell
cd relay
npm install
npx wrangler dev --port 8787
```

Relay `http://127.0.0.1:8787` adresinde açılır. Uygulama varsayılan olarak bu adrese bağlanır.
Relay adresi önceliği: ortam değişkeni `MPC_RELAY_URL` > `config.json` içindeki `relay_url` > varsayılan.

## Uygulamayı derleme ve çalıştırma

```powershell
powershell -ExecutionPolicy Bypass -File scripts/build.ps1
agent\dist\mpc.exe
```

İlk açılışta yerel bir kontrol sayfası (yalnızca `127.0.0.1`) tarayıcıda açılır. "AI bu PC'de
sizin yapabildiğiniz her şeyi yapabilecek" bilgilendirmesini onaylayınca uygulama relay'e kaydolur
ve bağlanır. Sayfada ve tepsi menüsünde adresi/key'i kopyalayabilir, duraklatabilir, key'i yenileyebilir
ve işlem günlüğünü görebilirsiniz. Ayarlar `%APPDATA%\Mpc` altında tutulur; gizli değerler Windows DPAPI ile şifrelenir.

## Bir AI'a bağlama

**MCP (Claude.ai, ChatGPT özel connector'ları, Cursor vb.):** Kontrol sayfasındaki **MCP adresini**
connector eklerken adres olarak girin. Bu adres gizli adres biçimindedir ve key adrese gömülüdür:

```
https://<relay>/k/<api_key>/mcp
```

Header girilemeyen connector'lar için bu biçim kullanılır; ayrıca bir kimlik doğrulama ayarlamayın.
Adresi kimseyle paylaşmayın; key'i içerir.

**REST / OpenAPI (GPT Actions ve adres + key ile API çağırabilen AI'lar):**

- OpenAPI şeması (uygulamanın gösterdiği gizli adres biçimi): `https://<relay>/k/<api_key>/openapi.json`.
  Alternatif olarak GPT Actions'ta Bearer kimlik doğrulaması kullanılacaksa `https://<relay>/d/<device_id>/openapi.json` ve
  `Authorization: Bearer <api_key>` biçimi de kullanılabilir.
- Araç çağrısı: `POST https://<relay>/d/<device_id>/api/tools/<araç_adı>` ve
  `Authorization: Bearer <api_key>` header'ı, gövde JSON argümanlardır.
- Duraklatılmışsa `423`, PC çevrimdışıysa `503 device_offline` döner.

Araçlar: `list_dir`, `read_file`, `write_file`, `edit_file`, `create_dir`, `move`, `copy`, `delete`,
`file_info`, `search_files`, `search_content`, `run_command`, `system_info`.

## Yetki sınırları: yönetici izni olmadan (kullanıcı notu)

Uygulama yönetici izni istemez; Windows'ta **sıradan kullanıcı** olarak
çalışır. Bunun sonucu olarak AI'ın erişimi, o kullanıcının hesabının
erişebildiği her şeyle sınırlıdır.

**Yapabilir:** kullanıcının kendi dosyaları (Masaüstü, Belgeler, İndirilenler,
diğer sürücüler vb.), kullanıcı adına program/komut çalıştırma, Windows
açılışında otomatik başlama (kullanıcı başlangıç ayarı ile).

**Yapamaz:** `Windows` ve `Program Files` gibi sistem klasörlerine yazmak,
başka kullanıcıların dosyalarına erişmek, sistem servisi kurmak.

> Bu sınırlar bir eksik değil, iyi bir güvenlik çizgisidir.

## Güvenlik ve riskler

Tasarım kararı: **tam erişim, işlem başına onay yok.** Kullanıcıya görünürlük ve kontrol sağlanır:

- API key uzun ve rastgele; tek tıkla yenilenebilir (eskisi anında geçersiz).
- `device_secret` ve `api_key` ayrıdır: AI'a verilen key ile uygulamanın relay bağlantısı ele geçirilemez.
- **Duraklat** düğmesi: tüm istekler anında reddedilir.
- Yerel işlem günlüğü: AI'ın her yaptığı görülebilir.
- Relay yalnızca TLS; içerik saklamaz; sadece key hash'lerini tutar.

Kabul edilen riskler:

- **Key sızıntısı:** key'i ele geçiren, PC'ye tam erişim kazanır; key'i yenileyin.
- **Prompt injection:** AI'ın okuduğu bir dosya veya web sayfası onu zararlı bir işleme yönlendirebilir;
  önlem olarak işlem günlüğü ve duraklatma vardır, ileride isteğe bağlı onay modu eklenecektir.
- Relay, AI servisleriyle HTTPS ile konuştuğu için içeriği **aktarırken** görür (uçtan uca şifreleme bu
  mimaride mümkün değildir); taahhüt, saklamamak ve loglamamaktır.

## Mevcut durum

**Aşama 1: çekirdek (`mpc.exe` + relay + MCP/REST araçları).** Henüz yayınlanmadı.
Herkese açık kullanımdan önce relay için bir **alan adı** alınmalı (sonradan değiştirmek dağıtılmış tüm
adresleri bozar) ve `mpc.exe` için **kod imzalama** yapılmalıdır; imzasız `.exe` SmartScreen uyarısı verir
ve antivirüslere şüpheli görünebilir. Yol haritası: Aşama 2 tarayıcı eklentisi, Aşama 3 OAuth, onay modu,
hesap/panel, macOS/Linux.

## Testler

```powershell
cd agent; go test ./...; cd ..              # uygulama birim testleri
cd relay; npx vitest run; cd ..             # relay testleri
powershell -ExecutionPolicy Bypass -File scripts/e2e.ps1   # uçtan uca (başarıda "E2E OK")
```

Uçtan uca betik, yerel `wrangler dev` relay'i ve `agent\dist\mpc.exe` dosyasını (önce `scripts/build.ps1`)
geçici bir `APPDATA` ile başlatır; gerçek ayarlarınıza dokunmaz. MCP çağrıları için
`@modelcontextprotocol/inspector` CLI kullanılır (ilk çalıştırmada indirilir).
