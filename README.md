<img src="assets/logo.svg" alt="Mpc logosu" width="96">

# Mpc

Mpc, Windows PC'nizi bir API'ye dönüştüren küçük bir uygulamadır. `mpc.exe`
sistem tepsisinde çalışır; size kalıcı bir **adres** ve bir **API key** verir.
Bunları kullandığınız AI'a (Claude.ai, ChatGPT, Cursor, GPT Actions vb.) verirsiniz;
AI de o PC'de dosya okuyabilir, oluşturabilir, düzenleyebilir ve komut çalıştırabilir.

Mimari: `AI servisi --HTTPS--> Relay (Cloudflare Worker + Durable Object) <--WebSocket-- mpc.exe`.
PC relay'e kendisi bağlanır (giden bağlantı); modem veya güvenlik duvarı ayarı gerekmez.
Relay içerik saklamaz ve loglamaz; yalnızca key'lerin SHA-256 özetlerini tutar.

**Ortak bir relay yoktur: Mpc'yi kullanmak isteyen herkes kendi relay'ini kendi Cloudflare hesabında
kurar** (ücretsiz plan yeterlidir). Böylece trafiğiniz yalnızca sizin işlettiğiniz sunucudan geçer ve
kimse başkasının relay'ine, kotasına veya iyi niyetine bağlı kalmaz. Uygulamada gömülü bir relay adresi
yoktur; ilk açılışta kontrol sayfası relay adresinizi sorar.

Depo yapısı: `agent/` (Go, `mpc.exe`), `relay/` (TypeScript, Cloudflare Worker),
`extension/` (tarayıcı eklentisi), `scripts/` (derleme ve uçtan uca test), `docs/` (tasarım belgesi), `assets/` (logo).

Logo `agent/internal/logo` içinde çizilir. Değiştirince `agent` klasöründe `go generate ./internal/logo`
çalıştırın: SVG, eklenti simgeleri ve exe simgesi yeniden üretilir.

## İndirme

Hazır `mpc.exe` ve tarayıcı eklentisi [Releases](https://github.com/ReL4xi0n/Mpc/releases) sayfasındadır.
Kurulum gerekmez: `mpc.exe`'yi istediğiniz klasöre koyup çalıştırın. Relay'i yine kendiniz yayına
alırsınız (aşağıda); bunun için Node.js gerekir, Go gerekmez.

`mpc.exe` henüz kod imzalı değildir: ilk açılışta Windows SmartScreen "Windows bilgisayarınızı korudu"
diyebilir. **Ek bilgi → Yine de çalıştır** ile açılır. Dosyanın bozulmadığını sürüm sayfasındaki
SHA-256 değeriyle doğrulayabilirsiniz: `Get-FileHash mpc.exe`.

## Gereksinimler

- Windows 10/11 x64 (yönetici izni gerekmez)
- Go (yalnızca uygulamayı kaynaktan derlemek için; kullanıcı klasörüne zip olarak kurulabilir)
- Node.js 22.19 veya üstü (relay, `wrangler dev` ve testler için)

## Relay'i yayına alma (kurulumun ilk adımı)

Kendi Cloudflare hesabınızla (ücretsiz plan yeterli):

```powershell
cd relay
npm install
npx wrangler login
npx wrangler deploy
```

`wrangler login` tarayıcıda Cloudflare onayı ister. `wrangler deploy` relay'in adresini yazar, örneğin
`https://mpc-relay.<hesabınız>.workers.dev` (yeni bir alt alan adının sertifikası birkaç dakikada hazır olur).
Tarayıcıda bu adres "Mpc relay" yazısını gösteriyorsa relay hazırdır.

Bu adresi `mpc.exe` ilk açılışta kontrol sayfasında sorar (bkz. "Uygulamayı derleme ve çalıştırma");
uygulama adresi kaydetmeden önce orada gerçekten bir Mpc relay'i olduğunu denetler. Alternatifler:

- Ortam değişkeni (kalıcı, kullanıcı düzeyinde; sonra uygulamayı yeniden başlatın):
  `setx MPC_RELAY_URL https://mpc-relay.<hesabınız>.workers.dev`
- veya uygulama kapalıyken `%APPDATA%\Mpc\config.json` içindeki `relay_url` alanı.

Relay adresi önceliği: ortam değişkeni `MPC_RELAY_URL` > `config.json` içindeki `relay_url` (kontrol
sayfasında girilen adres de buraya kaydedilir). İkisi de yoksa kontrol sayfası adresi sorar.

Uygulama, kayıtlı olduğu relay'den farklı bir relay'e yönlendirildiğinde ya da relay cihazı tanımadığında
(ör. relay verisi silindiğinde) **kendiliğinden yeniden kaydolur.** Bu durumda adres ve key değişir; kontrol
sayfası bunu bildirir. AI uygulamalarınızdaki adresi ve key'i yenileriyle güncelleyin.

Relay adresi `https` olmalıdır. `http` yalnızca bu bilgisayardaki bir relay için (`127.0.0.1`, `::1`,
`localhost`) kabul edilir; aksi hâlde uygulama "Relay adresi https olmalı" hatasıyla açılmaz. Böylece
uygulamanın relay'e bağlanırken kullandığı gizli değer ağda açık metin olarak dolaşmaz.

API key, `/k/<api_key>/...` biçimindeki adreslerde URL'nin parçasıdır. Bu yüzden Cloudflare'de bu Worker
için istek günlükleri (Workers Logs / Observability, Logpush vb.) **kapalı kalmalıdır.** `wrangler.jsonc`
bunu `"observability": { "enabled": false }` ile açıkça kapatır; panelden yeniden açmayın.

## Uygulamayı derleme ve çalıştırma

```powershell
powershell -ExecutionPolicy Bypass -File scripts/build.ps1
agent\dist\mpc.exe
```

İlk açılışta uygulamanın kendi penceresinde kontrol sayfası açılır (Windows 10/11'de hazır gelen
WebView2 ile; yoksa varsayılan tarayıcıda). Sayfa yalnızca `127.0.0.1` üzerinden sunulur. "AI bu PC'de
sizin yapabildiğiniz her şeyi yapabilecek" bilgilendirmesini onaylayın, ardından relay adresinizi girin;
uygulama relay'e kaydolur ve bağlanır. Relay adresi girilene kadar tepsi "Kurulum bekleniyor" gösterir. Sayfada ve tepsi menüsünde adresi/key'i kopyalayabilir, duraklatabilir, key'i yenileyebilir
ve işlem günlüğünü görebilirsiniz. Ayarlar `%APPDATA%\Mpc` altında tutulur; gizli değerler Windows DPAPI ile şifrelenir.
Ayar dosyası okunamazsa (ör. Windows parolası sıfırlandıktan sonra DPAPI çözemezse) uygulama dosyayı
`config.json.bad-<tarih-saat>` adıyla kenara alır, bunu bildirir ve ilk kurulumdaki gibi yeniden kaydolur.

## Bir AI'a bağlama

Claude.ai, ChatGPT ve GPT Actions bulutta çalışır; adresin yayındaki bir relay'i göstermesi gerekir
(bkz. "Relay'i yayına alma"). Yerel geliştirme relay'inin adresi (`http://127.0.0.1:8787/...`) yalnızca
bu PC'de çalışan istemcilerle kullanılabilir.

**MCP (Claude.ai, ChatGPT özel connector'ları, Cursor vb.):** Kontrol sayfasındaki **MCP adresini**
connector eklerken adres olarak girin. Bu adres gizli adres biçimindedir ve key adrese gömülüdür:

```
https://<relay>/k/<api_key>/mcp
```

Header girilemeyen connector'lar için bu biçim kullanılır; ayrıca bir kimlik doğrulama ayarlamayın.
Adresi kimseyle paylaşmayın; key'i içerir.

**REST / OpenAPI (GPT Actions ve adres + key ile API çağırabilen AI'lar):**

- OpenAPI şeması: kontrol sayfasındaki **OpenAPI adresi** (`https://<relay>/k/<api_key>/openapi.json`)
  şemayı içe aktarmak içindir (ör. GPT Actions'ta "URL'den içe aktar"). Şemadaki sunucu adresi
  `https://<relay>/d/<device_id>` biçimindedir ve **Bearer kimlik doğrulaması ister**: GPT Actions'ta
  kimlik doğrulamayı **API Key → Bearer** olarak ayarlayıp key'i girin; yoksa çağrılar `401` döner.
  Şema `https://<relay>/d/<device_id>/openapi.json` adresinden `Authorization: Bearer <api_key>` ile de alınabilir.
- Araç çağrısı: `POST https://<relay>/d/<device_id>/api/tools/<araç_adı>` ve
  `Authorization: Bearer <api_key>` header'ı, gövde JSON argümanlardır.
- Duraklatılmışsa `423`, PC çevrimdışıysa `503 device_offline` döner.

Araçlar: `list_dir`, `read_file`, `write_file`, `edit_file`, `create_dir`, `move`, `copy`, `delete`,
`file_info`, `search_files`, `search_content`, `run_command`, `system_info`.

## Tarayıcı eklentisi: Venice gibi MCP bağlayamayan AI'lar (Aşama 2)

Venice'in web sohbeti dışarıdan bir MCP sunucusuna bağlanamaz. `extension/` klasöründeki Chrome/Edge
eklentisi bu boşluğu doldurur: AI'a araçları anlatır, AI'ın cevabındaki araç çağrısını yakalar, kendi
relay'iniz üzerinden bu PC'de çalıştırır ve sonucu sohbete geri gönderir. İlk sürüm `venice.ai` içindir.

Kurulum (mağazada değil, klasörden yüklenir):

1. Chrome'da `chrome://extensions` (Edge'de `edge://extensions`) adresini açın, **Geliştirici modu**nu açın.
2. **Paketlenmemiş öğe yükle** → depodaki `extension` klasörünü seçin.
3. Araç çubuğundaki Mpc simgesine tıklayın, Mpc penceresindeki **MCP adresi**ni yapıştırın, **Kaydet ve dene**.

Kullanım: Venice'te sağ alttaki **Mpc** düğmesi paneli açar. **Araçları tanıt** mesaj kutusuna AI'a
araçları ve çağrı biçimini anlatan bir metin yazar; gönderin, sonra isteğinizi yazın ("masaüstümdeki
dosyaları listele"). AI bir araç çağırdığında eklenti çalıştırır ve sonucu kendiliğinden gönderir; her
çağrı panelde ve Mpc penceresinin işlem günlüğünde görünür.

- **Otomatik çalıştır** kapatılırsa her çağrı paneldeki **Çalıştır** düğmesini bekler. Açıkken de üst üste
  20 otomatik adımdan sonra durur; mesaj kutusuna yazmanız sayacı sıfırlar.
- Venice'te araç çağrısı ve sonuçları sohbet mesajı olarak gitmek zorunda (AI'ın görmesi gerekir); eklenti
  bunları sohbette küçük etiketlere katlar, tıklayınca açılır. Paneldeki **Araç mesajlarını küçült** ile kapatılabilir.
- API key yalnızca eklentinin arka plan bölümünde ve tarayıcının eklenti deposunda tutulur; Venice sayfası
  key'i görmez. Relay'e key URL'de değil `Authorization` başlığında gider.
- Sayfa açılırken ekranda olan çağrılar geçmiş sayılır ve çalıştırılmaz.
- Venice sayfasını değiştirirse eklentinin güncellenmesi gerekebilir.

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
- Uygulama relay'e yalnızca HTTPS ile bağlanır (bu bilgisayardaki yerel test relay'i hariç). Relay içerik
  saklamaz, sadece key hash'lerini tutar; platform istek günlükleri kapalıdır (key `/k/` adreslerinde geçer).

Kabul edilen riskler:

- **Key sızıntısı:** key'i ele geçiren, PC'ye tam erişim kazanır; key'i yenileyin.
- **Prompt injection:** AI'ın okuduğu bir dosya veya web sayfası onu zararlı bir işleme yönlendirebilir;
  önlem olarak işlem günlüğü ve duraklatma vardır, ileride isteğe bağlı onay modu eklenecektir.
- Relay, AI servisleriyle HTTPS ile konuştuğu için içeriği **aktarırken** görür (uçtan uca şifreleme bu
  mimaride mümkün değildir); taahhüt, saklamamak ve loglamamaktır.

## Mevcut durum

**v0.1.0 (ön sürüm):** Aşama 1 çekirdek (`mpc.exe` + relay + MCP/REST araçları) ve Aşama 2'nin ilk
adımı olan Venice eklentisi. `mpc.exe` henüz **kod imzalı değildir**; imzasız `.exe` SmartScreen uyarısı
verir ve antivirüslere şüpheli görünebilir. İmzalama, kararlı sürümden önce yapılacak. Yol haritası:
eklentiye başka AI siteleri, Aşama 3 OAuth, onay modu, hesap/panel, macOS/Linux.

## Geliştirme: relay'i yerelde çalıştırma

```powershell
cd relay
npm install
npx wrangler dev --port 8787
```

Relay `http://127.0.0.1:8787` adresinde açılır; kontrol sayfasına bu adresi girin veya
`MPC_RELAY_URL` ile verin. Yerel relay'e yalnızca bu bilgisayardan ulaşılır: geliştirme, testler ve bu
PC'de çalışan AI istemcileri için yeterlidir. **Claude.ai, ChatGPT gibi bulut AI servisleri `127.0.0.1`
adresine ulaşamaz.**

## Testler

```powershell
cd agent; go test ./...; cd ..              # uygulama birim testleri
cd relay; npx vitest run; cd ..             # relay testleri
node --test extension/test/*.test.js        # eklenti mantığı testleri
powershell -ExecutionPolicy Bypass -File scripts/e2e.ps1   # uçtan uca (başarıda "E2E OK")
```

Uçtan uca betik, yerel `wrangler dev` relay'i ve `agent\dist\mpc.exe` dosyasını (önce `scripts/build.ps1`)
geçici bir `APPDATA` ile başlatır ve relay adresini kontrol sayfasından girer; gerçek ayarlarınıza dokunmaz.
Yayındaki kendi relay'inizi denemek için: `scripts/e2e.ps1 -RelayUrl https://<relay-adresiniz>`. MCP çağrıları için
`@modelcontextprotocol/inspector` CLI kullanılır (ilk çalıştırmada indirilir).
