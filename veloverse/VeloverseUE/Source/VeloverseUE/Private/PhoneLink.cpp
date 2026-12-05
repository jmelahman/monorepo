#include "PhoneLink.h"

#include "Dom/JsonObject.h"
#include "HAL/FileManager.h"
#include "HAL/PlatformMisc.h"
#include "HAL/PlatformTime.h"
#include "HAL/Runnable.h"
#include "HAL/RunnableThread.h"
#include "Misc/Paths.h"
#include "Misc/ScopeLock.h"
#include "Serialization/JsonReader.h"
#include "Serialization/JsonSerializer.h"

#include <atomic>
#include <cstdio>
#include <cstring>
#include <string>
#include <vector>

#if PLATFORM_LINUX
#include <arpa/inet.h>
#include <ifaddrs.h>
#include <net/if.h>
#include <netinet/in.h>
#include <poll.h>
#include <sys/socket.h>
#include <unistd.h>

THIRD_PARTY_INCLUDES_START
#define UI UI_ST
#include <openssl/evp.h>
#include <openssl/pem.h>
#include <openssl/ssl.h>
#include <openssl/x509.h>
#include <openssl/x509v3.h>
#undef UI
THIRD_PARTY_INCLUDES_END
#endif

namespace
{
// Single-file mobile Web Bluetooth bridge page served at GET /.
static const char* const PhoneBridgeHtml = R"HTML(<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1">
<meta name="theme-color" content="#0d1016">
<meta name="apple-mobile-web-app-capable" content="yes">
<meta name="apple-mobile-web-app-status-bar-style" content="black-translucent">
<link rel="manifest" href="manifest.json">
<link rel="icon" href="icon.svg" type="image/svg+xml">
<title>Veloverse Phone Bridge</title>
<style>
  :root{--bg:#0d1016;--card:#171b24;--bdr:#283040;--txt:#eef2f7;--mut:#9aa5b8;--acc:#4da3ff;--ok:#3fb950;--err:#f85149}
  *{box-sizing:border-box}
  body{margin:0;padding:18px;background:var(--bg);color:var(--txt);font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif}
  h1{margin:0 0 4px;font-size:22px}
  .sub{color:var(--mut);font-size:13px;margin-bottom:16px}
  .card{background:var(--card);border:1px solid var(--bdr);border-radius:12px;padding:16px;margin-bottom:14px}
  .row{display:flex;gap:10px;flex-wrap:wrap}
  button{flex:1;min-width:140px;padding:14px 16px;border-radius:10px;border:0;font-size:15px;font-weight:600;cursor:pointer;background:var(--acc);color:#08101c}
  button.sec{background:#263042;color:var(--txt)}
  button:disabled{opacity:.5}
  .metrics{display:grid;grid-template-columns:repeat(3,1fr);gap:10px;text-align:center}
  .mval{font-size:32px;font-weight:700;letter-spacing:-0.02em}
  .mlbl{font-size:12px;color:var(--mut);text-transform:uppercase;letter-spacing:.05em}
  .pill{display:inline-block;padding:4px 10px;border-radius:999px;font-size:12px;font-weight:600;margin-right:6px;margin-top:6px;background:#232a38;color:var(--mut)}
  .pill.ok{background:rgba(63,185,80,.18);color:var(--ok)}
  .pill.err{background:rgba(248,81,73,.18);color:var(--err)}
  #log{font-family:ui-monospace,monospace;font-size:11px;color:var(--mut);max-height:140px;overflow:auto;white-space:pre-wrap}
</style>
</head>
<body>
<div style="display:flex;justify-content:space-between;align-items:center;gap:10px">
  <h1>Veloverse Phone Bridge</h1>
  <button id="btnInstall" class="sec" style="flex:0 0 auto;min-width:auto;padding:8px 12px;font-size:13px;display:none">Install App</button>
</div>
<div class="sub">Connect your trainer &amp; HR strap via phone Bluetooth &rarr; streams live to Veloverse.</div>

<div class="card">
  <div class="row">
    <button id="btnTrainer">Connect Trainer</button>
    <button id="btnHR" class="sec">Connect Heart Rate</button>
  </div>
  <div style="margin-top:8px">
    <span id="stBridge" class="pill">Bridge: ready</span>
    <span id="stTrainer" class="pill">Trainer: disconnected</span>
    <span id="stHR" class="pill">HR: disconnected</span>
  </div>
</div>

<div class="card metrics">
  <div><div class="mval" id="mWatts">0</div><div class="mlbl">Watts</div></div>
  <div><div class="mval" id="mCad">0</div><div class="mlbl">RPM</div></div>
  <div><div class="mval" id="mHR">--</div><div class="mlbl">BPM</div></div>
</div>

<div class="card">
  <div id="log">Ready. Tap "Connect Trainer" above.</div>
</div>

<script>
const UUID_FTMS = 0x1826, UUID_IBD = 0x2AD2, UUID_CP = 0x2AD9;
const UUID_CPS  = 0x1818, UUID_CPM = 0x2A63;
const UUID_HRS  = 0x180D, UUID_HRM = 0x2A37;

let trainerName = "", strapName = "", cpChar = null, wakeLock = null;
let trainerDev = null, strapDev = null;
let queue = [], sending = false, writeBusy = false;

const $ = id => document.getElementById(id);
function log(msg) {
  const el = $('log');
  el.textContent = `[${new Date().toLocaleTimeString()}] ${msg}\n` + el.textContent.slice(0, 2000);
}
function setPill(id, text, cls) {
  const el = $(id); el.textContent = text; el.className = 'pill ' + (cls || '');
}
function toHex(dv) {
  let s = '';
  for (let i = 0; i < dv.byteLength; i++) s += dv.getUint8(i).toString(16).padStart(2, '0');
  return s;
}
function fromHex(h) {
  const a = new Uint8Array(h.length / 2);
  for (let i = 0; i < a.length; i++) a[i] = parseInt(h.substr(i * 2, 2), 16);
  return a;
}
function previewIBD(dv) {
  if (dv.byteLength < 4) return;
  const flags = dv.getUint16(0, true);
  let o = 2;
  if (!(flags & 0x0001)) o += 2;
  if (flags & 0x0002) o += 2;
  if (flags & 0x0004) { if (o + 2 <= dv.byteLength) $('mCad').textContent = Math.round(dv.getUint16(o, true) * 0.5); o += 2; }
  if (flags & 0x0008) o += 2;
  if (flags & 0x0010) o += 3;
  if (flags & 0x0020) o += 2;
  if (flags & 0x0040) { if (o + 2 <= dv.byteLength) $('mWatts').textContent = dv.getInt16(o, true); o += 2; }
}
function previewCPM(dv) {
  if (dv.byteLength >= 4) $('mWatts').textContent = dv.getInt16(2, true);
}
function previewHRM(dv) {
  if (dv.byteLength < 2) return;
  const f = dv.getUint8(0);
  $('mHR').textContent = (f & 1) && dv.byteLength >= 3 ? dv.getUint16(1, true) : dv.getUint8(1);
}
async function keepAwake() {
  try { if ('wakeLock' in navigator && !wakeLock) wakeLock = await navigator.wakeLock.request('screen'); } catch {}
}

async function flush() {
  if (sending) return;
  if (!queue.length && !trainerName && !strapName) return;
  sending = true;
  const events = queue.splice(0, 32);
  try {
    const res = await fetch('ble', {
      method: 'POST',
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({ trainer: trainerName, strap: strapName, events })
    });
    if (!res.ok) throw new Error('HTTP ' + res.status);
    setPill('stBridge', 'Bridge: live', 'ok');
    const data = await res.json();
    if (data.write && cpChar && !writeBusy) {
      writeBusy = true;
      try {
        await cpChar.writeValueWithResponse(fromHex(data.write));
      } catch (e) {
        try { await cpChar.writeValue(fromHex(data.write)); } catch (e2) { log('CP write err: ' + e2); }
      } finally { writeBusy = false; }
    }
  } catch (e) {
    setPill('stBridge', 'Bridge: offline', 'err');
  } finally {
    sending = false;
  }
}
setInterval(flush, 250);

$('btnTrainer').onclick = async () => {
  if (trainerDev && trainerDev.gatt && trainerDev.gatt.connected) {
    trainerDev.gatt.disconnect();
    trainerDev = null; trainerName = ""; cpChar = null;
    $('btnTrainer').textContent = 'Connect Trainer';
    setPill('stTrainer', 'Trainer: disconnected', '');
    log('Trainer disconnected');
    flush();
    return;
  }
  if (!navigator.bluetooth) {
    log('Web Bluetooth unavailable. On Android Chrome open https://<PC_IP>:8443 directly (served by Veloverse). On iOS use Bluefy browser.');
    setPill('stTrainer', 'No Web Bluetooth', 'err');
    return;
  }
  try {
    await keepAwake();
    const dev = await navigator.bluetooth.requestDevice({
      filters: [{ services: [UUID_FTMS] }, { services: [UUID_CPS] }],
      optionalServices: [UUID_FTMS, UUID_CPS, UUID_HRS]
    });
    trainerDev = dev;
    trainerName = dev.name || 'Smart Trainer';
    setPill('stTrainer', 'Connecting ' + trainerName + '...', '');
    log('Selected ' + trainerName);
    dev.addEventListener('gattserverdisconnected', () => {
      cpChar = null; trainerName = "";
      $('btnTrainer').textContent = 'Connect Trainer';
      setPill('stTrainer', 'Trainer: disconnected', 'err');
      log('Trainer disconnected');
    });
    const server = await dev.gatt.connect();
    let gotAny = false;
    try {
      const ftms = await server.getPrimaryService(UUID_FTMS);
      const ibd = await ftms.getCharacteristic(UUID_IBD);
      await ibd.startNotifications();
      ibd.addEventListener('characteristicvaluechanged', e => {
        previewIBD(e.target.value);
        queue.push({ c: UUID_IBD, hex: toHex(e.target.value) });
      });
      gotAny = true;
      try {
        cpChar = await ftms.getCharacteristic(UUID_CP);
        await cpChar.startNotifications();
        cpChar.addEventListener('characteristicvaluechanged', e => {
          queue.push({ reply: toHex(e.target.value) });
        });
        log('FTMS + Control Point ready');
      } catch (e) { log('FTMS data ready (no CP: ' + e + ')'); }
    } catch {}
    if (!gotAny) {
      const cps = await server.getPrimaryService(UUID_CPS);
      const cpm = await cps.getCharacteristic(UUID_CPM);
      await cpm.startNotifications();
      cpm.addEventListener('characteristicvaluechanged', e => {
        previewCPM(e.target.value);
        queue.push({ c: UUID_CPM, hex: toHex(e.target.value) });
      });
      log('Cycling Power Service ready');
    }
    setPill('stTrainer', 'Trainer: ' + trainerName, 'ok');
    $('btnTrainer').textContent = 'Disconnect Trainer';
    flush();
  } catch (e) {
    log('Trainer connect error: ' + e);
    setPill('stTrainer', 'Trainer: error', 'err');
  }
};

$('btnHR').onclick = async () => {
  if (strapDev && strapDev.gatt && strapDev.gatt.connected) {
    strapDev.gatt.disconnect();
    strapDev = null; strapName = "";
    $('btnHR').textContent = 'Connect Heart Rate';
    setPill('stHR', 'HR: disconnected', '');
    log('HR disconnected');
    flush();
    return;
  }
  if (!navigator.bluetooth) { log('Web Bluetooth unavailable.'); return; }
  try {
    await keepAwake();
    const dev = await navigator.bluetooth.requestDevice({ filters: [{ services: [UUID_HRS] }] });
    strapDev = dev;
    strapName = dev.name || 'HR Strap';
    dev.addEventListener('gattserverdisconnected', () => {
      strapName = "";
      $('btnHR').textContent = 'Connect Heart Rate';
      setPill('stHR', 'HR: disconnected', 'err');
      log('HR disconnected');
    });
    const server = await dev.gatt.connect();
    const hrs = await server.getPrimaryService(UUID_HRS);
    const hrm = await hrs.getCharacteristic(UUID_HRM);
    await hrm.startNotifications();
    hrm.addEventListener('characteristicvaluechanged', e => {
      previewHRM(e.target.value);
      queue.push({ c: UUID_HRM, hex: toHex(e.target.value) });
    });
    setPill('stHR', 'HR: ' + strapName, 'ok');
    $('btnHR').textContent = 'Disconnect Heart Rate';
    log('HR ready: ' + strapName);
    flush();
  } catch (e) {
    log('HR connect error: ' + e);
  }
};

let deferredPrompt = null;
if ('serviceWorker' in navigator) {
  navigator.serviceWorker.register('sw.js').catch(() => {});
}
window.addEventListener('beforeinstallprompt', e => {
  e.preventDefault();
  deferredPrompt = e;
  $('btnInstall').style.display = 'inline-block';
});
$('btnInstall').onclick = async () => {
  if (!deferredPrompt) return;
  deferredPrompt.prompt();
  await deferredPrompt.userChoice;
  deferredPrompt = null;
  $('btnInstall').style.display = 'none';
};
</script>
</body>
</html>
)HTML";

static const char* const PhoneBridgeManifest = R"JSON({
  "name": "Veloverse Phone Bridge",
  "short_name": "Veloverse",
  "start_url": "./",
  "scope": "./",
  "display": "standalone",
  "background_color": "#0d1016",
  "theme_color": "#0d1016",
  "icons": [
    {
      "src": "icon.svg",
      "sizes": "any",
      "type": "image/svg+xml",
      "purpose": "any maskable"
    }
  ]
})JSON";

static const char* const PhoneBridgeIconSvg = R"SVG(<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 192 192">
  <rect width="192" height="192" rx="40" fill="#0d1016"/>
  <circle cx="58" cy="126" r="28" fill="none" stroke="#4da3ff" stroke-width="10"/>
  <circle cx="134" cy="126" r="28" fill="none" stroke="#4da3ff" stroke-width="10"/>
  <path d="M58 126 L88 76 L124 76 L134 126 M88 76 L96 126 L58 126 M112 58 L130 58" fill="none" stroke="#eef2f7" stroke-width="9" stroke-linecap="round" stroke-linejoin="round"/>
</svg>)SVG";

static const char* const PhoneBridgeSwJs = R"JS(self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', e => e.waitUntil(self.clients.claim()));
self.addEventListener('fetch', e => e.respondWith(fetch(e.request)));
)JS";

bool ParseHex(const FString& Hex, Veloverse::Ble::Bytes& Out)
{
	const int32 Len = Hex.Len();
	if (Len <= 0 || (Len & 1) != 0)
	{
		return false;
	}
	Out.clear();
	Out.reserve(Len / 2);
	auto Nibble = [](TCHAR Ch) -> int32
	{
		if (Ch >= '0' && Ch <= '9') return Ch - '0';
		if (Ch >= 'a' && Ch <= 'f') return 10 + (Ch - 'a');
		if (Ch >= 'A' && Ch <= 'F') return 10 + (Ch - 'A');
		return -1;
	};
	for (int32 i = 0; i < Len; i += 2)
	{
		const int32 Hi = Nibble(Hex[i]);
		const int32 Lo = Nibble(Hex[i + 1]);
		if (Hi < 0 || Lo < 0)
		{
			Out.clear();
			return false;
		}
		Out.push_back(static_cast<uint8_t>((Hi << 4) | Lo));
	}
	return true;
}

std::string ToHex(const Veloverse::Ble::Bytes& Data)
{
	static const char Digits[] = "0123456789abcdef";
	std::string Out;
	Out.reserve(Data.size() * 2);
	for (uint8_t B : Data)
	{
		Out.push_back(Digits[B >> 4]);
		Out.push_back(Digits[B & 0x0F]);
	}
	return Out;
}

#if PLATFORM_LINUX
// The interfaces' own IPv4 addresses, best first: a private LAN range on a physical-looking
// interface, then any other non-loopback one. Container and VM bridges (docker0, br-*, virbr*,
// veth*) come last: a phone can't reach them.
static FString BestInterfaceIp()
{
	ifaddrs* List = nullptr;
	if (getifaddrs(&List) != 0)
	{
		return FString();
	}
	FString Best;
	int BestRank = -1;
	for (ifaddrs* It = List; It; It = It->ifa_next)
	{
		if (!It->ifa_addr || It->ifa_addr->sa_family != AF_INET || !(It->ifa_flags & IFF_UP) ||
		    (It->ifa_flags & IFF_LOOPBACK))
		{
			continue;
		}
		const uint32 Ip = ntohl(reinterpret_cast<sockaddr_in*>(It->ifa_addr)->sin_addr.s_addr);
		const std::string Name = It->ifa_name ? It->ifa_name : "";
		const bool bVirtual = Name.rfind("docker", 0) == 0 || Name.rfind("br-", 0) == 0 ||
		                      Name.rfind("virbr", 0) == 0 || Name.rfind("veth", 0) == 0;
		const bool bPrivate = (Ip >> 24) == 10 || (Ip >> 16) == 0xC0A8 || (Ip >> 20) == 0xAC1;
		const bool bLinkLocal = (Ip >> 16) == 0xA9FE;
		const int Rank = bVirtual || bLinkLocal ? 0 : (bPrivate ? 2 : 1);
		if (Rank > BestRank)
		{
			char Buf[INET_ADDRSTRLEN] = {};
			if (inet_ntop(AF_INET, &reinterpret_cast<sockaddr_in*>(It->ifa_addr)->sin_addr, Buf,
			              sizeof(Buf)))
			{
				Best = UTF8_TO_TCHAR(Buf);
				BestRank = Rank;
			}
		}
	}
	freeifaddrs(List);
	return Best;
}
#endif

// The address a phone on the same network can reach. The route to a public address names the
// LAN interface; with no default route (offline, or a VPN or firewall in the way) the
// interfaces themselves are listed. "localhost" only when there is no network at all.
FString DetectLanIp()
{
#if PLATFORM_LINUX
	const int Fd = socket(AF_INET, SOCK_DGRAM, 0);
	if (Fd >= 0)
	{
		sockaddr_in Dst{};
		Dst.sin_family = AF_INET;
		Dst.sin_port = htons(53);
		inet_pton(AF_INET, "8.8.8.8", &Dst.sin_addr);
		if (connect(Fd, reinterpret_cast<sockaddr*>(&Dst), sizeof(Dst)) == 0)
		{
			sockaddr_in Local{};
			socklen_t Len = sizeof(Local);
			if (getsockname(Fd, reinterpret_cast<sockaddr*>(&Local), &Len) == 0 &&
			    Local.sin_addr.s_addr != htonl(INADDR_ANY) &&
			    (ntohl(Local.sin_addr.s_addr) >> 24) != 127)
			{
				char Buf[INET_ADDRSTRLEN] = {};
				if (inet_ntop(AF_INET, &Local.sin_addr, Buf, sizeof(Buf)))
				{
					close(Fd);
					return UTF8_TO_TCHAR(Buf);
				}
			}
		}
		close(Fd);
	}
	const FString FromInterfaces = BestInterfaceIp();
	if (!FromInterfaces.IsEmpty())
	{
		return FromInterfaces;
	}
#endif
	return TEXT("localhost");
}

#if PLATFORM_LINUX
static bool EnsureBridgeCert(const FString& LanIp, std::string& OutCertPath, std::string& OutKeyPath)
{
	FString Home = FPlatformMisc::GetEnvironmentVariable(TEXT("HOME"));
	if (Home.IsEmpty())
	{
		Home = TEXT("/tmp");
	}
	const FString Dir = FPaths::Combine(Home, TEXT(".config/Veloverse"));
	IFileManager::Get().MakeDirectory(*Dir, true);
	const FString CertF = FPaths::Combine(Dir, TEXT("bridge_cert.pem"));
	const FString KeyF = FPaths::Combine(Dir, TEXT("bridge_key.pem"));
	const FString IpF = FPaths::Combine(Dir, TEXT("bridge_ip.txt"));
	OutCertPath = TCHAR_TO_UTF8(*CertF);
	OutKeyPath = TCHAR_TO_UTF8(*KeyF);
	FString SavedIp;
	if (IFileManager::Get().FileExists(*CertF) && IFileManager::Get().FileExists(*KeyF) &&
	    FFileHelper::LoadFileToString(SavedIp, *IpF) && SavedIp.TrimStartAndEnd() == LanIp)
	{
		return true;
	}
	FFileHelper::SaveStringToFile(LanIp, *IpF);

	EVP_PKEY* Pkey = nullptr;
	EVP_PKEY_CTX* Kctx = EVP_PKEY_CTX_new_id(EVP_PKEY_RSA, nullptr);
	if (!Kctx || EVP_PKEY_keygen_init(Kctx) <= 0 || EVP_PKEY_CTX_set_rsa_keygen_bits(Kctx, 2048) <= 0 ||
	    EVP_PKEY_keygen(Kctx, &Pkey) <= 0)
	{
		if (Kctx) EVP_PKEY_CTX_free(Kctx);
		if (Pkey) EVP_PKEY_free(Pkey);
		return false;
	}
	EVP_PKEY_CTX_free(Kctx);

	X509* Cert = X509_new();
	if (!Cert)
	{
		EVP_PKEY_free(Pkey);
		return false;
	}
	X509_set_version(Cert, 2);
	ASN1_INTEGER_set(X509_get_serialNumber(Cert), 1);
	X509_gmtime_adj(X509_get_notBefore(Cert), -3600);
	X509_gmtime_adj(X509_get_notAfter(Cert), 365L * 24L * 3600L);
	X509_set_pubkey(Cert, Pkey);

	const std::string IpUtf8 = TCHAR_TO_UTF8(*LanIp);
	X509_NAME* Name = X509_get_subject_name(Cert);
	X509_NAME_add_entry_by_txt(Name, "CN", MBSTRING_ASC, reinterpret_cast<const unsigned char*>(IpUtf8.c_str()), -1,
	                           -1, 0);
	X509_set_issuer_name(Cert, Name);

	// SubjectAltName so Android Chrome accepts the self-signed cert cleanly for the LAN IP.
	const std::string San = (LanIp == TEXT("localhost") ? "DNS:localhost" : ("IP:" + IpUtf8 + ",DNS:localhost"));
	X509V3_CTX V3Ctx;
	X509V3_set_ctx_nodb(&V3Ctx);
	X509V3_set_ctx(&V3Ctx, Cert, Cert, nullptr, nullptr, 0);
	if (X509_EXTENSION* Ext = X509V3_EXT_conf_nid(nullptr, &V3Ctx, NID_subject_alt_name, San.c_str()))
	{
		X509_add_ext(Cert, Ext, -1);
		X509_EXTENSION_free(Ext);
	}

	const bool bSigned = X509_sign(Cert, Pkey, EVP_sha256()) > 0;
	bool bWrote = false;
	if (bSigned)
	{
		FILE* Fc = std::fopen(OutCertPath.c_str(), "wb");
		FILE* Fk = std::fopen(OutKeyPath.c_str(), "wb");
		if (Fc && Fk)
		{
			bWrote = PEM_write_X509(Fc, Cert) == 1 &&
			         PEM_write_PrivateKey(Fk, Pkey, nullptr, nullptr, 0, nullptr, nullptr) == 1;
		}
		if (Fc) std::fclose(Fc);
		if (Fk) std::fclose(Fk);
	}
	X509_free(Cert);
	EVP_PKEY_free(Pkey);
	return bWrote;
}

static int BindListenSocket(int32 StartPort, int32& OutPort, int32 MaxTries = 11)
{
	for (int32 Offset = 0; Offset < MaxTries; ++Offset)
	{
		const int32 Candidate = StartPort + Offset;
		const int Fd = socket(AF_INET, SOCK_STREAM, 0);
		if (Fd < 0) return -1;
		int One = 1;
		setsockopt(Fd, SOL_SOCKET, SO_REUSEADDR, &One, sizeof(One));
		sockaddr_in Addr{};
		Addr.sin_family = AF_INET;
		Addr.sin_addr.s_addr = INADDR_ANY;
		Addr.sin_port = htons(static_cast<uint16_t>(Candidate));
		if (bind(Fd, reinterpret_cast<sockaddr*>(&Addr), sizeof(Addr)) == 0 && listen(Fd, 8) == 0)
		{
			OutPort = Candidate;
			return Fd;
		}
		close(Fd);
	}
	return -1;
}
#endif
} // namespace

struct FPhoneLink::FImpl : public FRunnable
{
	struct FEvent
	{
		uint16_t CharUuid = 0;
		bool bReply = false;
		Veloverse::Ble::Bytes Data;
	};

	int32 Port = 8765;
	int32 HttpsPort = 8443;
	FString LanIp;
	std::atomic<bool> bStop{false};
	std::atomic<bool> bHttpsReady{false};
	std::atomic<double> LastSeenWall{-100.0};
	mutable FCriticalSection Lock;
	FString TrainerName;
	FString StrapName;
	std::vector<FEvent> Incoming;
	std::vector<Veloverse::Ble::Bytes> Outgoing;
	FRunnableThread* Thread = nullptr;
	int ListenFd = -1;
	int TlsListenFd = -1;
#if PLATFORM_LINUX
	SSL_CTX* TlsCtx = nullptr;
#endif

	explicit FImpl(int32 InPort) : Port(InPort), LanIp(DetectLanIp())
	{
		Thread = FRunnableThread::Create(this, TEXT("VeloversePhoneBridge"), 0, TPri_BelowNormal);
	}

	virtual ~FImpl() override
	{
		bStop = true;
#if PLATFORM_LINUX
		if (ListenFd >= 0)
		{
			shutdown(ListenFd, SHUT_RDWR);
			close(ListenFd);
			ListenFd = -1;
		}
		if (TlsListenFd >= 0)
		{
			shutdown(TlsListenFd, SHUT_RDWR);
			close(TlsListenFd);
			TlsListenFd = -1;
		}
#endif
		if (Thread)
		{
			Thread->WaitForCompletion();
			delete Thread;
			Thread = nullptr;
		}
#if PLATFORM_LINUX
		if (TlsCtx)
		{
			SSL_CTX_free(TlsCtx);
			TlsCtx = nullptr;
		}
#endif
	}

	bool ActiveNow() const { return (FPlatformTime::Seconds() - LastSeenWall.load()) < 5.0; }

	void HandlePostBle(const std::string& Body, std::string& OutJson)
	{
		LastSeenWall.store(FPlatformTime::Seconds());
		FString JsonStr = UTF8_TO_TCHAR(Body.c_str());
		TSharedPtr<FJsonObject> Root;
		TSharedRef<TJsonReader<>> Reader = TJsonReaderFactory<>::Create(JsonStr);
		if (FJsonSerializer::Deserialize(Reader, Root) && Root.IsValid())
		{
			FScopeLock Guard(&Lock);
			FString TName, SName;
			if (Root->TryGetStringField(TEXT("trainer"), TName))
			{
				TrainerName = TName;
			}
			if (Root->TryGetStringField(TEXT("strap"), SName))
			{
				StrapName = SName;
			}
			const TArray<TSharedPtr<FJsonValue>>* Events = nullptr;
			if (Root->TryGetArrayField(TEXT("events"), Events) && Events)
			{
				for (const TSharedPtr<FJsonValue>& Val : *Events)
				{
					const TSharedPtr<FJsonObject>* Obj = nullptr;
					if (!Val.IsValid() || !Val->TryGetObject(Obj) || !Obj || !Obj->IsValid())
					{
						continue;
					}
					FString ReplyHex;
					if ((*Obj)->TryGetStringField(TEXT("reply"), ReplyHex))
					{
						FEvent Ev;
						Ev.bReply = true;
						if (ParseHex(ReplyHex, Ev.Data))
						{
							Incoming.push_back(MoveTemp(Ev));
						}
						continue;
					}
					double CharNum = 0.0;
					FString DataHex;
					if ((*Obj)->TryGetNumberField(TEXT("c"), CharNum) &&
					    (*Obj)->TryGetStringField(TEXT("hex"), DataHex))
					{
						FEvent Ev;
						Ev.CharUuid = static_cast<uint16_t>(CharNum);
						if (ParseHex(DataHex, Ev.Data))
						{
							Incoming.push_back(MoveTemp(Ev));
						}
					}
				}
				if (Incoming.size() > 128)
				{
					Incoming.erase(Incoming.begin(), Incoming.begin() + (Incoming.size() - 128));
				}
			}
		}

		Veloverse::Ble::Bytes NextWrite;
		{
			FScopeLock Guard(&Lock);
			if (!Outgoing.empty())
			{
				NextWrite = MoveTemp(Outgoing.front());
				Outgoing.erase(Outgoing.begin());
			}
		}
		if (!NextWrite.empty())
		{
			OutJson = "{\"write\":\"" + ToHex(NextWrite) + "\"}";
		}
		else
		{
			OutJson = "{}";
		}
	}

	std::string BuildResponse(const std::string& Req, size_t HeaderEnd, size_t ContentLen)
	{
		if (Req.rfind("OPTIONS ", 0) == 0)
		{
			return "HTTP/1.1 204 No Content\r\n"
			       "Access-Control-Allow-Origin: *\r\n"
			       "Access-Control-Allow-Methods: GET, POST, OPTIONS\r\n"
			       "Access-Control-Allow-Headers: Content-Type\r\n"
			       "Connection: close\r\n\r\n";
		}
		if (Req.rfind("POST /ble", 0) == 0 && HeaderEnd != std::string::npos)
		{
			std::string JsonOut;
			HandlePostBle(Req.substr(HeaderEnd + 4, ContentLen), JsonOut);
			return "HTTP/1.1 200 OK\r\n"
			       "Content-Type: application/json\r\n"
			       "Access-Control-Allow-Origin: *\r\n"
			       "Content-Length: " +
			       std::to_string(JsonOut.size()) + "\r\nConnection: close\r\n\r\n" + JsonOut;
		}
		if (Req.rfind("GET /manifest.json", 0) == 0)
		{
			const std::string Body(PhoneBridgeManifest);
			return "HTTP/1.1 200 OK\r\n"
			       "Content-Type: application/manifest+json\r\n"
			       "Cache-Control: no-cache\r\n"
			       "Content-Length: " +
			       std::to_string(Body.size()) + "\r\nConnection: close\r\n\r\n" + Body;
		}
		if (Req.rfind("GET /icon.svg", 0) == 0)
		{
			const std::string Body(PhoneBridgeIconSvg);
			return "HTTP/1.1 200 OK\r\n"
			       "Content-Type: image/svg+xml\r\n"
			       "Cache-Control: public, max-age=86400\r\n"
			       "Content-Length: " +
			       std::to_string(Body.size()) + "\r\nConnection: close\r\n\r\n" + Body;
		}
		if (Req.rfind("GET /sw.js", 0) == 0)
		{
			const std::string Body(PhoneBridgeSwJs);
			return "HTTP/1.1 200 OK\r\n"
			       "Content-Type: application/javascript; charset=utf-8\r\n"
			       "Cache-Control: no-cache\r\n"
			       "Content-Length: " +
			       std::to_string(Body.size()) + "\r\nConnection: close\r\n\r\n" + Body;
		}
		if (Req.rfind("HEAD /", 0) == 0)
		{
			return "HTTP/1.1 200 OK\r\n"
			       "Content-Type: text/html; charset=utf-8\r\n"
			       "Content-Length: 0\r\n"
			       "Connection: close\r\n\r\n";
		}
		if (Req.rfind("GET /", 0) == 0)
		{
			const std::string Body(PhoneBridgeHtml);
			return "HTTP/1.1 200 OK\r\n"
			       "Content-Type: text/html; charset=utf-8\r\n"
			       "Cache-Control: no-store\r\n"
			       "Content-Length: " +
			       std::to_string(Body.size()) + "\r\nConnection: close\r\n\r\n" + Body;
		}
		return "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n";
	}

	virtual uint32 Run() override
	{
#if PLATFORM_LINUX
		ListenFd = BindListenSocket(Port, Port);
		if (ListenFd >= 0)
		{
			UE_LOG(LogTemp, Display, TEXT("PHONE BRIDGE: listening on http://%s:%d"), *LanIp, Port);
		}
		else
		{
			UE_LOG(LogTemp, Warning, TEXT("PHONE BRIDGE: bind/listen on HTTP ports %d..%d failed"), Port, Port + 10);
		}

		// In-process HTTPS (port 8443..8453) so Android Chrome Web Bluetooth works without a Python proxy.
		std::string CertPath, KeyPath;
		if (EnsureBridgeCert(LanIp, CertPath, KeyPath))
		{
			TlsCtx = SSL_CTX_new(TLS_server_method());
			if (TlsCtx && SSL_CTX_use_certificate_file(TlsCtx, CertPath.c_str(), SSL_FILETYPE_PEM) == 1 &&
			    SSL_CTX_use_PrivateKey_file(TlsCtx, KeyPath.c_str(), SSL_FILETYPE_PEM) == 1)
			{
				TlsListenFd = BindListenSocket(HttpsPort, HttpsPort);
				if (TlsListenFd >= 0)
				{
					bHttpsReady.store(true);
					UE_LOG(LogTemp, Display, TEXT("PHONE BRIDGE: listening on https://%s:%d (in-process TLS)"), *LanIp,
					       HttpsPort);
				}
				else
				{
					UE_LOG(LogTemp, Warning, TEXT("PHONE BRIDGE: bind/listen on HTTPS ports %d..%d failed"), HttpsPort,
					       HttpsPort + 10);
				}
			}
			else
			{
				UE_LOG(LogTemp, Warning, TEXT("PHONE BRIDGE: failed to load TLS cert/key"));
			}
		}

		if (ListenFd < 0 && TlsListenFd < 0)
		{
			return 0;
		}

		auto ServeClient = [this](int Client, bool bTls)
		{
			timeval Tv{2, 0};
			setsockopt(Client, SOL_SOCKET, SO_RCVTIMEO, &Tv, sizeof(Tv));
			setsockopt(Client, SOL_SOCKET, SO_SNDTIMEO, &Tv, sizeof(Tv));

			SSL* Ssl = nullptr;
			if (bTls)
			{
				Ssl = SSL_new(TlsCtx);
				if (!Ssl)
				{
					close(Client);
					return;
				}
				SSL_set_fd(Ssl, Client);
				if (SSL_accept(Ssl) <= 0)
				{
					SSL_free(Ssl);
					close(Client);
					return;
				}
			}

			std::string Req;
			char Buf[4096];
			size_t HeaderEnd = std::string::npos;
			size_t ContentLen = 0;
			while (Req.size() < 65536)
			{
				const ssize_t N =
				    bTls ? SSL_read(Ssl, Buf, static_cast<int>(sizeof(Buf))) : recv(Client, Buf, sizeof(Buf), 0);
				if (N <= 0) break;
				Req.append(Buf, static_cast<size_t>(N));
				if (HeaderEnd == std::string::npos)
				{
					HeaderEnd = Req.find("\r\n\r\n");
					if (HeaderEnd != std::string::npos)
					{
						std::string Lower = Req.substr(0, HeaderEnd);
						for (char& C : Lower) C = static_cast<char>(tolower(static_cast<unsigned char>(C)));
						const size_t ClPos = Lower.find("content-length:");
						if (ClPos != std::string::npos)
						{
							ContentLen = static_cast<size_t>(strtoul(Lower.c_str() + ClPos + 15, nullptr, 10));
						}
					}
				}
				if (HeaderEnd != std::string::npos && Req.size() >= HeaderEnd + 4 + ContentLen)
				{
					break;
				}
			}

			if (!Req.empty())
			{
				const std::string Resp = BuildResponse(Req, HeaderEnd, ContentLen);
				size_t Sent = 0;
				while (Sent < Resp.size())
				{
					const ssize_t W = bTls ? SSL_write(Ssl, Resp.data() + Sent, static_cast<int>(Resp.size() - Sent))
					                       : send(Client, Resp.data() + Sent, Resp.size() - Sent, MSG_NOSIGNAL);
					if (W <= 0) break;
					Sent += static_cast<size_t>(W);
				}
			}
			if (Ssl)
			{
				SSL_shutdown(Ssl);
				SSL_free(Ssl);
			}
			close(Client);
		};

		while (!bStop)
		{
			pollfd Pfds[2];
			int NFds = 0;
			int HttpIdx = -1, TlsIdx = -1;
			if (ListenFd >= 0)
			{
				HttpIdx = NFds;
				Pfds[NFds++] = {ListenFd, POLLIN, 0};
			}
			if (TlsListenFd >= 0)
			{
				TlsIdx = NFds;
				Pfds[NFds++] = {TlsListenFd, POLLIN, 0};
			}
			const int Ready = poll(Pfds, static_cast<nfds_t>(NFds), 250);
			if (Ready <= 0) continue;
			if (HttpIdx >= 0 && (Pfds[HttpIdx].revents & POLLIN))
			{
				const int Client = accept(ListenFd, nullptr, nullptr);
				if (Client >= 0) ServeClient(Client, false);
			}
			if (TlsIdx >= 0 && (Pfds[TlsIdx].revents & POLLIN))
			{
				const int Client = accept(TlsListenFd, nullptr, nullptr);
				if (Client >= 0) ServeClient(Client, true);
			}
		}
#endif
		return 0;
	}
};

FPhoneLink::FPhoneLink(int32 InPort) : Impl(MakeUnique<FImpl>(InPort)) {}
FPhoneLink::~FPhoneLink() = default;

bool FPhoneLink::IsActive() const { return Impl && Impl->ActiveNow(); }

FString FPhoneLink::BridgeUrl() const
{
	if (!Impl) return TEXT("");
	if (Impl->bHttpsReady.load())
	{
		return FString::Printf(TEXT("https://%s:%d"), *Impl->LanIp, Impl->HttpsPort);
	}
	return FString::Printf(TEXT("http://%s:%d"), *Impl->LanIp, Impl->Port);
}

FString FPhoneLink::Name() const
{
	if (!Impl) return TEXT("Phone bridge");
	FScopeLock Guard(&Impl->Lock);
	if (Impl->ActiveNow() && !Impl->TrainerName.IsEmpty())
	{
		return FString::Printf(TEXT("Phone: %s"), *Impl->TrainerName);
	}
	return FString::Printf(TEXT("Phone bridge (%s)"), *BridgeUrl());
}

void FPhoneLink::Poll(Veloverse::Ble::FSession& Session, double Now)
{
	if (!Impl) return;
	std::vector<FImpl::FEvent> Batch;
	{
		FScopeLock Guard(&Impl->Lock);
		Batch.swap(Impl->Incoming);
	}
	for (const FImpl::FEvent& Ev : Batch)
	{
		if (Ev.bReply)
		{
			Session.Reply(Ev.Data);
		}
		else
		{
			Session.Notify(Ev.CharUuid, Ev.Data, Now);
		}
	}
}

void FPhoneLink::Write(const Veloverse::Ble::Bytes& ControlPoint)
{
	if (!Impl || ControlPoint.empty()) return;
	FScopeLock Guard(&Impl->Lock);
	Impl->Outgoing.push_back(ControlPoint);
	if (Impl->Outgoing.size() > 8)
	{
		Impl->Outgoing.erase(Impl->Outgoing.begin());
	}
}

bool FPhoneLink::HasTrainer() const
{
	if (!Impl || !Impl->ActiveNow()) return false;
	FScopeLock Guard(&Impl->Lock);
	return !Impl->TrainerName.IsEmpty();
}

TArray<FString> FPhoneLink::Devices() const
{
	TArray<FString> Out;
	if (!Impl || !Impl->ActiveNow()) return Out;
	FScopeLock Guard(&Impl->Lock);
	if (!Impl->TrainerName.IsEmpty())
	{
		Out.Add(FString::Printf(TEXT("Phone: %s"), *Impl->TrainerName));
	}
	return Out;
}

FString FPhoneLink::Picked() const
{
	if (!Impl || !Impl->ActiveNow()) return FString();
	FScopeLock Guard(&Impl->Lock);
	return Impl->TrainerName.IsEmpty() ? FString() : FString::Printf(TEXT("Phone: %s"), *Impl->TrainerName);
}

void FPhoneLink::Pick(const FString& Device) {}

TArray<FSensor> FPhoneLink::Sensors() const
{
	TArray<FSensor> Out;
	if (!Impl) return Out;
	FScopeLock Guard(&Impl->Lock);
	const bool bLive = Impl->ActiveNow();
	if (bLive && !Impl->TrainerName.IsEmpty())
	{
		Out.Add({FString::Printf(TEXT("Phone: %s"), *Impl->TrainerName), FSensor::EKind::Trainer, true, true});
	}
	else
	{
		Out.Add({FString::Printf(TEXT("Phone bridge: %s"), *BridgeUrl()), FSensor::EKind::Trainer, false, false});
	}
	if (bLive && !Impl->StrapName.IsEmpty())
	{
		Out.Add({FString::Printf(TEXT("Phone: %s"), *Impl->StrapName), FSensor::EKind::Heart, true, true});
	}
	return Out;
}

void FPhoneLink::PickStrap(const FString& Device) {}
