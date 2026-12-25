#include "PhoneLink.h"

#include "Dom/JsonObject.h"
#include "HAL/FileManager.h"
#include "HAL/PlatformMisc.h"
#include "HAL/PlatformTime.h"
#include "HAL/Runnable.h"
#include "HAL/RunnableThread.h"
#include "Misc/FileHelper.h"
#include "Misc/Paths.h"
#include "Misc/ScopeLock.h"
#include "Serialization/JsonReader.h"
#include "Serialization/JsonSerializer.h"

#include <atomic>
#include <cstdio>
#include <cstring>
#include <string>
#include <vector>

// The bridge runs on Linux and Windows; elsewhere the link is there and never hears from a phone.
#define WITH_PHONE_BRIDGE (PLATFORM_LINUX || PLATFORM_WINDOWS)

#if PLATFORM_LINUX
#include <arpa/inet.h>
#include <ifaddrs.h>
#include <net/if.h>
#include <netinet/in.h>
#include <poll.h>
#include <sys/socket.h>
#include <unistd.h>
#elif PLATFORM_WINDOWS
#include "RideRecord.h"

#include "Windows/AllowWindowsPlatformTypes.h"
#include <winsock2.h>
#include <ws2tcpip.h>
#include <iphlpapi.h>
#include "Windows/HideWindowsPlatformTypes.h"
#endif

#if WITH_PHONE_BRIDGE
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
// (Adjacent literals: MSVC caps a single string literal at 16 KB.)
static const char* const PhoneBridgeHtml = R"HTML(<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1,viewport-fit=cover">
<meta name="theme-color" content="#000000">
<meta name="apple-mobile-web-app-capable" content="yes">
<meta name="apple-mobile-web-app-status-bar-style" content="black-translucent">
<link rel="manifest" href="manifest.json">
<link rel="icon" href="icon.svg" type="image/svg+xml">
<title>Veloverse</title>
<style>
:root{--ink:#F9FAFC;--mut:#9AA4B2;--soft:#C4CCD8;--card:#111418;--chip:#10161C;--btn:#1C232C;--face:#040506;--line:#1B2028;--acc:#FFAD50;--ok:#34D399;--hr:#FF6B6B}
*{box-sizing:border-box;-webkit-tap-highlight-color:transparent}
html,body{margin:0;background:#000;color:var(--ink);font-family:Roboto,system-ui,-apple-system,"Segoe UI",sans-serif;font-variant-numeric:tabular-nums}
button{font-family:inherit;border:0;cursor:pointer;color:var(--ink)}
button:disabled{opacity:.4;cursor:default}
.scr{min-height:100dvh;display:none;flex-direction:column;gap:12px;padding:calc(env(safe-area-inset-top) + 14px) 14px calc(env(safe-area-inset-bottom) + 18px)}
.scr.on{display:flex}
.lbl{font-size:12px;font-weight:700;letter-spacing:.12em;color:var(--mut)}
.row{display:flex;align-items:center;justify-content:space-between;gap:8px}
.pill{display:inline-flex;align-items:center;gap:6px;height:30px;padding:0 11px;border-radius:999px;background:var(--chip);font-size:12px;font-weight:500;color:var(--soft)}
.dot{width:8px;height:8px;border-radius:50%;background:#4B5563;flex:none}
.face{flex:1;display:flex;flex-direction:column;gap:10px;background:var(--face);border:1px solid var(--line);border-radius:28px;padding:16px 14px 14px;box-shadow:inset 0 0 0 6px #0A0C0F;min-height:0}
.rule{height:1px;background:rgba(255,255,255,.1)}
.big{text-align:center;line-height:1;padding:2px 0 4px;white-space:nowrap}
.big b{font-size:min(96px,24vw);font-weight:700;letter-spacing:-.03em}
.big i{font-style:normal;font-size:min(32px,8vw);font-weight:700;color:var(--mut)}
.zbar{display:grid;grid-template-columns:repeat(7,1fr);gap:5px;padding:0 4px}
.zbar span{height:10px;border-radius:4px;background:#1C222A}
.cells{display:grid;grid-template-columns:1fr 1fr;gap:10px;margin-top:4px}
.cell{background:var(--card);border-radius:14px;padding:11px 14px;min-height:80px;display:flex;flex-direction:column;justify-content:space-between}
.cell b{font-size:40px;font-weight:700;line-height:1}
.route{text-align:left;background:var(--card);border-radius:14px;padding:12px 14px 10px;display:flex;flex-direction:column;gap:6px;width:100%}
.step{display:flex;align-items:center;gap:10px;background:var(--chip);border-radius:18px;padding:8px}
.sq{width:52px;height:52px;border-radius:14px;background:var(--btn);display:flex;align-items:center;justify-content:center;flex:none}
.acts{display:grid;grid-template-columns:repeat(3,1fr);gap:10px}
.act{height:64px;border-radius:16px;background:var(--chip);font-size:13px;font-weight:700;display:flex;flex-direction:column;align-items:center;justify-content:center;gap:4px}
.act.hot{background:var(--acc);color:#1A0F02}
.seg{display:inline-flex;background:var(--chip);border-radius:999px;padding:3px}
.seg button{height:26px;padding:0 12px;border-radius:999px;background:none;font-size:12px;font-weight:700;color:var(--mut)}
.seg button.on{background:var(--btn);color:var(--ink)}
.sheet{position:fixed;inset:0;background:rgba(0,0,0,.6);display:none;flex-direction:column;justify-content:flex-end;z-index:5}
.sheet.on{display:flex}
.sheet>div{background:#0B0E12;border-top:1px solid var(--line);border-radius:24px 24px 0 0;padding:10px 14px calc(env(safe-area-inset-bottom) + 24px);display:flex;flex-direction:column;gap:8px;max-height:85dvh;overflow:auto}
.ritem{display:flex;justify-content:space-between;align-items:center;min-height:56px;padding:0 16px;border-radius:14px;background:var(--card);font-size:15px;font-weight:700;text-align:left}
.ritem.cur{background:#1A1610;outline:1px solid rgba(255,173,80,.45)}
.ritem em{font-style:normal;font-size:12px;letter-spacing:.08em;color:var(--acc)}
.pair{display:flex;align-items:center;gap:14px;background:var(--chip);border-radius:18px;padding:14px 14px 14px 16px}
.pair .ic{width:44px;height:44px;border-radius:12px;background:var(--btn);display:flex;align-items:center;justify-content:center;flex:none}
.pair .go{height:44px;min-width:92px;padding:0 16px;border-radius:12px;font-size:15px;font-weight:700;background:var(--acc);color:#1A0F02}
.pair .go.off{background:var(--btn);color:var(--ink)}
.check{display:grid;grid-template-columns:repeat(3,1fr);gap:10px;background:var(--face);border:1px solid var(--line);border-radius:18px;padding:14px 8px;text-align:center}
.check b{display:block;font-size:30px;font-weight:700}
.cta{height:56px;border-radius:16px;background:var(--acc);color:#1A0F02;font-size:17px;font-weight:700}
.note{margin:0;text-align:center;font-size:13px;line-height:1.4;color:var(--mut)}
#log{font-family:ui-monospace,monospace;font-size:11px;color:var(--mut);max-height:120px;overflow:auto;white-space:pre-wrap;margin-top:8px}
.wbar{display:flex;justify-content:space-between;align-items:center;height:52px;padding:0 20px;color:#05070A;background:#94A3B8}
.wbar b{font-size:15px;font-weight:900;letter-spacing:.1em;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.blocks{position:relative;height:88px;margin:0 14px 16px;display:flex;align-items:flex-end;gap:2px}
.blocks span{border-radius:3px 3px 0 0;min-width:1px}
.gfx{display:none;flex-direction:column;gap:10px;background:#14161A;border:1px solid var(--acc);border-radius:14px;padding:12px 14px}
.gfx.on{display:flex}
.gfxT{font-size:14px;font-weight:600;line-height:1.35}
.gfxB{display:flex;gap:8px}
.gfxB button{flex:1;height:44px;border-radius:12px;background:#1F2329;color:var(--ink);font-size:15px;font-weight:700}
.gfxB .gYes{background:var(--acc);color:#1A0F02}
.wait{background:#1A1610;color:var(--acc);border-radius:14px;padding:10px 14px;font-size:13px;font-weight:500;text-align:center;display:none}
</style>
</head>
<body>

<!-- Connect: pair the trainer and strap, see that they read, then open the computer -->
<section id="scConnect" class="scr on" style="gap:16px;padding-top:calc(env(safe-area-inset-top) + 40px)">
  <div style="display:flex;flex-direction:column;gap:8px;padding:0 4px">
    <div class="row"><span class="lbl" style="font-size:13px;letter-spacing:.14em">VELOVERSE</span>
      <button id="btnInstall" class="pill" style="display:none">Install app</button></div>
    <h1 style="margin:0;font-size:32px;font-weight:700;line-height:1.15">Pair your bike</h1>
    <p style="margin:0;font-size:15px;line-height:1.45;color:var(--soft)">Your phone talks to the trainer and strap over Bluetooth, and shows your ride as the bike computer does.</p>
  </div>
  <div id="found" style="display:flex;align-items:center;gap:10px;background:var(--chip);border:1px solid var(--line);border-radius:16px;padding:14px 16px">
    <span class="dot" id="foundDot" style="width:10px;height:10px"></span>
    <div><div style="font-size:15px;font-weight:700" id="foundText">Looking for Veloverse…</div>
      <div style="font-size:13px;color:var(--mut)" id="foundHost"></div></div>
  </div>
  <div style="display:flex;flex-direction:column;gap:10px">
    <div class="pair">
      <span class="ic"><svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="#FFAD50" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="5.5" cy="17.5" r="3.5"/><circle cx="18.5" cy="17.5" r="3.5"/><path d="M15 6a1 1 0 1 0 0-2 1 1 0 0 0 0 2zM12 17.5V14l-3-3 4-3 2 3h2"/></svg></span>
      <div style="flex:1;min-width:0"><div style="font-size:16px;font-weight:700">Smart trainer</div>
        <div style="font-size:13px;color:var(--mut)" id="trSub">Not connected</div></div>
      <button class="go" id="btnTrainer">Pair</button>
    </div>
    <div class="pair">
      <span class="ic"><svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="#FF6B6B" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M19 14c1.49-1.46 3-3.21 3-5.5A5.5 5.5 0 0 0 16.5 3c-1.76 0-3 .5-4.5 2-1.5-1.5-2.74-2-4.5-2A5.5 5.5 0 0 0 2 8.5c0 2.3 1.5 4.05 3 5.5l7 7Z"/></svg></span>
      <div style="flex:1;min-width:0"><div style="font-size:16px;font-weight:700">Heart rate</div>
        <div style="font-size:13px;color:var(--mut)" id="hrSub">Optional</div></div>
      <button class="go" id="btnHR">Pair</button>
    </div>
  </div>
  <div class="check">
    <div><b id="cW">--</b><span class="lbl" style="font-size:11px">WATTS</span></div>
    <div><b id="cR">--</b><span class="lbl" style="font-size:11px">RPM</span></div>
    <div><b id="cH" style="color:var(--hr)">--</b><span class="lbl" style="font-size:11px">BPM</span></div>
  </div>
  <details style="color:var(--mut);font-size:13px;padding:0 4px"><summary>Details</summary><div id="log">Ready.</div></details>
  <div style="flex:1"></div>
  <button class="cta" id="btnOpen">Open bike computer</button>
  <p class="note">Keep this screen on while you ride. Add it to your home screen to open it in one tap. Pairing is optional: the computer works as a remote on its own.</p>
</section>

<!-- The bike computer: the same face as the one on the stem -->
<section id="scRide" class="scr">
  <div class="row" style="height:32px;padding:0 2px">
    <div style="display:flex;gap:6px">
      <button class="pill" id="pTr"><svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="m7 7 10 10-5 5V2l5 5L7 17"/></svg><span id="pTrT">Trainer</span></button>
      <button class="pill" id="pHr"><svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M19 14c1.49-1.46 3-3.21 3-5.5A5.5 5.5 0 0 0 16.5 3c-1.76 0-3 .5-4.5 2-1.5-1.5-2.74-2-4.5-2A5.5 5.5 0 0 0 2 8.5c0 2.3 1.5 4.05 3 5.5l7 7Z"/></svg>Strap</button>
    </div>
    <div class="seg mode"><button data-m="ride" class="on">Ride</button><button data-m="wo">Workout</button></div>
  </div>
  <div class="wait"></div>
  <div class="gfx"><div class="gfxT"></div><div class="gfxB"><button class="gYes" data-cmd="gfx:1">Switch</button><button class="gNo" data-cmd="gfx:0">Keep</button></div></div>
  <div class="face">
    <div class="row" style="align-items:baseline;padding:0 4px">
      <span style="display:inline-flex;align-items:center;gap:8px"><span class="dot linkDot"></span><span class="lbl" style="font-size:13px;letter-spacing:.14em">VELOVERSE</span></span>
      <span style="font-size:16px;font-weight:700" class="clock">--:--</span>
    </div>
    <div class="rule"></div>
    <div class="row" style="align-items:baseline;padding:2px 4px 0">
      <span class="lbl" style="font-size:14px;letter-spacing:.14em">POWER</span>
      <span style="font-size:16px;font-weight:700" id="zName">Z1</span>
    </div>
    <div class="big"><b id="vW">--</b><i> W</i></div>
    <div class="zbar" id="zBar"><span></span><span></span><span></span><span></span><span></span><span></span><span></span></div>
    <div class="cells">
      <div class="cell"><span class="lbl" id="uSpd">KM/H</span><b id="vSpd">--</b></div>
      <div class="cell"><span class="lbl">RPM</span><b id="vRpm">--</b></div>
      <div class="cell"><span class="lbl">GRADE</span><b id="vGr">--</b></div>
      <div class="cell"><span class="lbl">BPM</span><b id="vHr" style="color:var(--hr)">--</b></div>
    </div>
    <button class="route" id="btnRoute" aria-label="Change route" style="margin-top:auto">
      <div class="row" style="width:100%">
        <span style="display:inline-flex;align-items:center;gap:6px;min-width:0" class="lbl"><span id="rTitle" style="color:var(--soft);overflow:hidden;text-overflow:ellipsis;white-space:nowrap">ROUTE</span><svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="#FFAD50" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" style="flex:none"><path d="m6 9 6 6 6-6"/></svg></span>
        <span style="font-size:14px;font-weight:700;white-space:nowrap" id="rDist">--</span>
      </div>
      <svg width="100%" height="44" viewBox="0 0 330 44" preserveAspectRatio="none" aria-hidden="true">
        <path id="pFill" d="" fill="#1C222A"/><path id="pLine" d="" fill="none" stroke="#4B5563" stroke-width="1.5" vector-effect="non-scaling-stroke"/>
        <rect id="pDone" x="0" y="0" width="0" height="44" fill="rgba(255,173,80,0.10)"/>
        <line id="pAt" x1="0" y1="0" x2="0" y2="44" stroke="#FFAD50" stroke-width="2" vector-effect="non-scaling-stroke"/>
      </svg>
    </button>
  </div>
  <div class="step">
    <button class="sq" data-cmd="diff:-5" aria-label="Easier"><svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round"><path d="M5 12h14"/></svg></button>
    <div style="flex:1;text-align:center"><div class="lbl" style="font-size:11px">TRAINER DIFFICULTY</div><div style="font-size:24px;font-weight:700" id="vDiff">--</div></div>
    <button class="sq" data-cmd="diff:5" aria-label="Harder"><svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round"><path d="M5 12h14M12 5v14"/></svg></button>
  </div>
  <div class="acts">
    <button class="act pause"></button>
    <button class="act" data-cmd="view"><svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m16 13 5.2 3.5a.5.5 0 0 0 .8-.4V7.9a.5.5 0 0 0-.8-.4L16 10.5"/><rect x="2" y="6" width="14" height="12" rx="2"/></svg><span id="vView">View</span></button>
    <button class="act" data-cmd="hud"><svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="3" width="18" height="18" rx="2"/><path d="M3 9h18M9 21V9"/></svg><span id="vHud">HUD</span></button>
  </div>
</section>

<!-- The workout: the step's target big, the plan below it -->
<section id="scWo" class="scr">
  <div class="row" style="height:32px;padding:0 2px">
    <span style="font-size:15px;font-weight:700;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;min-width:0" id="woName">Workout</span>
    <div class="seg mode"><button data-m="ride">Ride</button><button data-m="wo" class="on">Workout</button></div>
  </div>
  <div class="wait"></div>
  <div class="gfx"><div class="gfxT"></div><div class="gfxB"><button class="gYes" data-cmd="gfx:1">Switch</button><button class="gNo" data-cmd="gfx:0">Keep</button></div></div>
  <div class="face" style="padding:0;gap:0;overflow:hidden">
    <div class="wbar" id="wBar"><b id="wStep">STEP</b><span style="font-size:18px;font-weight:900" id="wLeft">--:--</span></div>
    <div style="display:flex;flex-direction:column;align-items:center;padding:18px 16px 6px">
      <span class="lbl" style="font-size:13px;letter-spacing:.14em">TARGET</span>
      <span style="font-size:min(112px,28vw);font-weight:900;letter-spacing:-.03em;line-height:1.05" id="wTgt">--</span>
      <span style="font-size:14px;font-weight:500;color:var(--mut)" id="wPct"></span>
    </div>
    <div style="display:grid;grid-template-columns:repeat(3,1fr);gap:8px;padding:10px 14px;text-align:center">
)HTML"
R"HTML(      <div class="cell" style="min-height:0;padding:12px 4px"><span class="lbl" style="font-size:11px">3S W</span><b id="wW" style="font-size:34px">--</b></div>
      <div class="cell" style="min-height:0;padding:12px 4px"><span class="lbl" style="font-size:11px">RPM</span><b id="wR" style="font-size:34px">--</b></div>
      <div class="cell" style="min-height:0;padding:12px 4px"><span class="lbl" style="font-size:11px">BPM</span><b id="wH" style="font-size:34px;color:var(--hr)">--</b></div>
    </div>
    <div style="flex:1"></div>
    <div class="row lbl" style="padding:0 14px 6px"><span id="wNext" style="overflow:hidden;text-overflow:ellipsis;white-space:nowrap">NEXT</span><span id="wTime" style="white-space:nowrap">--</span></div>
    <div class="blocks" id="wBlocks"></div>
  </div>
  <div class="step">
    <button class="sq" data-cmd="bias:-5" aria-label="Easier by 5 percent"><svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round"><path d="M5 12h14"/></svg></button>
    <div style="flex:1;text-align:center"><div class="lbl" style="font-size:11px">INTENSITY</div><div style="font-size:24px;font-weight:700" id="wInt">100%</div></div>
    <button class="sq" data-cmd="bias:5" aria-label="Harder by 5 percent"><svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round"><path d="M5 12h14M12 5v14"/></svg></button>
  </div>
  <div class="acts">
    <button class="act pause"></button>
    <button class="act" data-cmd="skip"><svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m5 4 10 8-10 8z"/><path d="M19 5v14"/></svg>Skip step</button>
    <button class="act" data-cmd="erg"><svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M13 2 3 14h9l-1 8 10-12h-9l1-8z"/></svg><span id="wErg">ERG</span></button>
  </div>
</section>

<!-- Switch route -->
<div class="sheet" id="sheet"><div>
  <span style="align-self:center;width:40px;height:4px;border-radius:2px;background:#2A313B"></span>
  <div class="row" style="padding:6px 4px 2px"><span style="font-size:20px;font-weight:700">Switch route</span>
    <button class="sq" id="btnClose" style="width:44px;height:44px;border-radius:12px" aria-label="Close"><svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round"><path d="M6 6l12 12M18 6 6 18"/></svg></button></div>
  <p style="margin:0 4px 4px;font-size:13px;line-height:1.4;color:var(--mut)">Your ride carries on: time, distance and the workout keep going.</p>
  <div id="rList" style="display:flex;flex-direction:column;gap:8px"></div>
</div></div>

<script>
const UUID_FTMS = 0x1826, UUID_IBD = 0x2AD2, UUID_CP = 0x2AD9;
const UUID_CPS  = 0x1818, UUID_CPM = 0x2A63;
const UUID_HRS  = 0x180D, UUID_HRM = 0x2A37;
const ZONES = ['#94A3B8','#38BDF8','#34D399','#FBBF24','#FB923C','#F87171','#C084FC'];
const TOPS = [0.55, 0.75, 0.90, 1.05, 1.20, 1.50];
const VIEWS = ['Eyes', 'Cockpit', 'Chase', 'Steady'];

let trainerName = "", strapName = "", cpChar = null, wakeLock = null;
let trainerDev = null, strapDev = null;
let queue = [], cmds = [], sending = false, writeBusy = false;
let S = null, lastOk = 0, screen = 'connect', mode = 'auto', samples = [];

const $ = id => document.getElementById(id);
const all = sel => document.querySelectorAll(sel);
function log(msg) {
  const el = $('log');
  el.textContent = `[${new Date().toLocaleTimeString()}] ${msg}\n` + el.textContent.slice(0, 2000);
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
  if (flags & 0x0004) { if (o + 2 <= dv.byteLength) $('cR').textContent = Math.round(dv.getUint16(o, true) * 0.5); o += 2; }
  if (flags & 0x0008) o += 2;
  if (flags & 0x0010) o += 3;
  if (flags & 0x0020) o += 2;
  if (flags & 0x0040) { if (o + 2 <= dv.byteLength) $('cW').textContent = dv.getInt16(o, true); o += 2; }
}
function previewCPM(dv) {
  if (dv.byteLength >= 4) $('cW').textContent = dv.getInt16(2, true);
}
function previewHRM(dv) {
  if (dv.byteLength < 2) return;
  const f = dv.getUint8(0);
  $('cH').textContent = (f & 1) && dv.byteLength >= 3 ? dv.getUint16(1, true) : dv.getUint8(1);
}
async function keepAwake() {
  try { if ('wakeLock' in navigator && !wakeLock) { wakeLock = await navigator.wakeLock.request('screen'); wakeLock.addEventListener('release', () => wakeLock = null); } } catch {}
}
document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'visible' && screen !== 'connect') keepAwake(); });

// One POST a quarter second carries the sensors' notifications and the computer's commands to the
// game, and brings back the trainer's next control-point write and the ride's state.
async function flush() {
  if (sending) return;
  sending = true;
  const events = queue.splice(0, 32);
  const sent = cmds.splice(0, cmds.length);
  try {
    const res = await fetch('ble', {
      method: 'POST',
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({ trainer: trainerName, strap: strapName, events, cmds: sent })
    });
    if (!res.ok) throw new Error('HTTP ' + res.status);
    const data = await res.json();
    lastOk = Date.now();
    if (data.state && data.state.t !== undefined) onState(data.state);
    if (data.write && cpChar && !writeBusy) {
      writeBusy = true;
      try {
        await cpChar.writeValueWithResponse(fromHex(data.write));
      } catch (e) {
        try { await cpChar.writeValue(fromHex(data.write)); } catch (e2) { log('CP write err: ' + e2); }
      } finally { writeBusy = false; }
    }
  } catch (e) {
    // Lost commands are stale by the time the link's back: drop them rather than replay them.
  } finally {
    sending = false;
  }
}
setInterval(flush, 250);

function send(cmd) {
  cmds.push(cmd);
  if (navigator.vibrate) navigator.vibrate(10);
  flush();
}

// ---- Connect ----
function paintSensors() {
  const tOn = !!trainerName, hOn = !!strapName;
  $('trSub').textContent = tOn ? trainerName + ' · connected' : 'Not connected';
  $('trSub').style.color = tOn ? 'var(--ok)' : 'var(--mut)';
  $('btnTrainer').textContent = tOn ? 'Forget' : 'Pair';
  $('btnTrainer').classList.toggle('off', tOn);
  $('hrSub').textContent = hOn ? strapName + ' · connected' : 'Optional';
  $('hrSub').style.color = hOn ? 'var(--ok)' : 'var(--mut)';
  $('btnHR').textContent = hOn ? 'Forget' : 'Pair';
  $('btnHR').classList.toggle('off', hOn);
  $('pTrT').textContent = tOn ? trainerName.split(' ')[0] : 'Trainer';
  $('pTr').style.color = tOn ? 'var(--ok)' : 'var(--mut)';
  $('pHr').style.color = hOn ? 'var(--hr)' : 'var(--mut)';
  if (!tOn) $('cW').textContent = $('cR').textContent = '--';
  if (!hOn) $('cH').textContent = '--';
}

$('btnTrainer').onclick = async () => {
  if (trainerDev && trainerDev.gatt && trainerDev.gatt.connected) {
    trainerDev.gatt.disconnect();
    trainerDev = null; trainerName = ""; cpChar = null;
    paintSensors(); log('Trainer disconnected'); flush();
    return;
  }
  if (!navigator.bluetooth) {
    log('Web Bluetooth unavailable. On Android Chrome open https://<PC_IP>:8443 directly (served by Veloverse). On iOS use Bluefy browser.');
    $('trSub').textContent = 'This browser has no Bluetooth: see Details';
    return;
  }
  try {
    await keepAwake();
    const dev = await navigator.bluetooth.requestDevice({
      filters: [{ services: [UUID_FTMS] }, { services: [UUID_CPS] }],
      optionalServices: [UUID_FTMS, UUID_CPS, UUID_HRS]
    });
    trainerDev = dev;
    $('trSub').textContent = 'Connecting ' + (dev.name || 'trainer') + '…';
    log('Selected ' + (dev.name || 'Smart Trainer'));
    dev.addEventListener('gattserverdisconnected', () => {
      cpChar = null; trainerName = ""; paintSensors(); log('Trainer disconnected');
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
    trainerName = dev.name || 'Smart Trainer';
    paintSensors(); flush();
  } catch (e) {
    log('Trainer connect error: ' + e);
    paintSensors();
  }
};

$('btnHR').onclick = async () => {
  if (strapDev && strapDev.gatt && strapDev.gatt.connected) {
    strapDev.gatt.disconnect();
    strapDev = null; strapName = "";
    paintSensors(); log('HR disconnected'); flush();
    return;
  }
  if (!navigator.bluetooth) { log('Web Bluetooth unavailable.'); $('hrSub').textContent = 'This browser has no Bluetooth'; return; }
  try {
    await keepAwake();
    const dev = await navigator.bluetooth.requestDevice({ filters: [{ services: [UUID_HRS] }] });
    strapDev = dev;
    dev.addEventListener('gattserverdisconnected', () => { strapName = ""; paintSensors(); log('HR disconnected'); });
    const server = await dev.gatt.connect();
    const hrs = await server.getPrimaryService(UUID_HRS);
    const hrm = await hrs.getCharacteristic(UUID_HRM);
    await hrm.startNotifications();
    hrm.addEventListener('characteristicvaluechanged', e => {
      previewHRM(e.target.value);
      queue.push({ c: UUID_HRM, hex: toHex(e.target.value) });
    });
    strapName = dev.name || 'HR Strap';
    paintSensors(); log('HR ready: ' + strapName); flush();
  } catch (e) {
    log('HR connect error: ' + e);
  }
};

// ---- Screens ----
function show(name) {
  screen = name;
  $('scConnect').classList.toggle('on', name === 'connect');
  $('scRide').classList.toggle('on', name === 'ride');
  $('scWo').classList.toggle('on', name === 'wo');
  if (name !== 'connect') keepAwake();
  paintControls(); paintNumbers();
}
function pickScreen() {
  if (screen === 'connect') return;
  const want = mode !== 'ride' && S && S.wo ? 'wo' : 'ride';
  if (want !== screen) show(want);
}
$('btnOpen').onclick = () => { mode = 'auto'; show('ride'); pickScreen(); };
$('pTr').onclick = $('pHr').onclick = () => show('connect');
all('.mode button').forEach(b => b.onclick = () => { mode = b.dataset.m; show(mode === 'wo' && S && S.wo ? 'wo' : 'ride'); });
all('[data-cmd]').forEach(b => b.onclick = () => send(b.dataset.cmd));
all('.act.pause').forEach(b => b.onclick = () => { if (S && S.on && !S.done) send(S.paused ? 'resume' : 'pause'); });
$('btnRoute').onclick = () => { if (S && S.routes && S.routes.length) { paintRoutes(); $('sheet').classList.add('on'); } };
$('btnClose').onclick = () => $('sheet').classList.remove('on');
$('sheet').onclick = e => { if (e.target === $('sheet')) $('sheet').classList.remove('on'); };

// ---- The ride's state ----
function onState(st) {
  S = st;
  const now = Date.now();
  samples.push([now, st.w || 0]);
  while (samples.length && now - samples[0][0] > 3000) samples.shift();
  pickScreen();
  paintControls();
}
function zoneOf(w) {
  const ftp = (S && S.ftp) || 200;
  let z = 0;
  while (z < 6 && w >= TOPS[z] * ftp) z++;
  return z;
}
function mmss(sec) {
  sec = Math.max(0, Math.round(sec));
  const h = Math.floor(sec / 3600), m = Math.floor(sec / 60) % 60, s = sec % 60;
  return (h ? h + ':' + String(m).padStart(2, '0') : m) + ':' + String(s).padStart(2, '0');
}
function linkLive() { return Date.now() - lastOk < 2000; }

// The buttons follow each reply; the numbers (below) are held a second, as the stem computer's are.
function paintControls() {
  const live = linkLive() && S;
  all('.linkDot').forEach(d => d.style.background = live ? 'var(--ok)' : '#4B5563');
  let wait = '';
  if (!linkLive()) wait = 'Not reaching Veloverse: is the game running on this Wi-Fi?';
  else if (!S) wait = 'Connected. Start a ride on the PC to see it here.';
  else if (!S.on) wait = 'Waiting for the ride to start';
  else if (S.done) wait = 'Ride finished';
  all('.wait').forEach(w => { w.textContent = wait; w.style.display = wait ? 'block' : 'none'; });
  if (!S) return;
  // The game's graphics suggestion, answered here or on the PC (ARidePawn::AnswerGraphicsOffer).
  all('.gfx').forEach(g => {
    g.classList.toggle('on', !!S.gfx);
    if (!S.gfx) return;
    g.querySelector('.gfxT').textContent = `Graphics: ${S.gfx.fps} fps on ${S.gfx.from}. Switch to ${S.gfx.to}?`;
    g.querySelector('.gYes').textContent = 'Use ' + S.gfx.to;
    g.querySelector('.gNo').textContent = 'Keep ' + S.gfx.from;
  });
  const can = S.on && !S.done;
  all('.act.pause').forEach(b => {
    b.disabled = !can;
    b.classList.toggle('hot', !!S.paused);
    b.innerHTML = S.paused
      ? '<svg width="20" height="20" viewBox="0 0 24 24" fill="currentColor"><path d="M7 4.5v15l12-7.5z"/></svg>Resume'
      : '<svg width="20" height="20" viewBox="0 0 24 24" fill="currentColor"><rect x="6" y="4.5" width="4" height="15" rx="1"/><rect x="14" y="4.5" width="4" height="15" rx="1"/></svg>Pause';
  });
  $('vView').textContent = VIEWS[S.view] || 'View';
  $('vHud').textContent = S.hud ? 'HUD on' : 'HUD off';
  $('vHud').parentElement.style.color = S.hud ? 'var(--ink)' : 'var(--mut)';
  $('vDiff').textContent = Math.round(S.diff) + '%';
  $('btnRoute').disabled = !can;
  all('.mode').forEach(m => m.style.visibility = S.wo ? 'visible' : 'hidden');
  if (S.wo) {
    $('woName').textContent = S.wo.name;
    $('wInt').textContent = Math.round((1 + S.wo.bias) * 100) + '%';
    $('wErg').textContent = S.wo.erg ? 'ERG on' : 'ERG off';
    $('wErg').parentElement.style.color = S.wo.erg ? 'var(--ok)' : 'var(--mut)';
  }
  if ($('sheet').classList.contains('on')) paintRoutes();
}

function paintRoutes() {
  const list = $('rList');
  list.textContent = '';
  S.routes.forEach((title, i) => {
    const b = document.createElement('button');
    b.className = 'ritem' + (i === S.route ? ' cur' : '');
    const t = document.createElement('span'); t.textContent = title;
    b.appendChild(t);
    if (i === S.route) { const m = document.createElement('em'); m.textContent = 'RIDING'; b.appendChild(m); }
)HTML"
R"HTML(    else b.onclick = () => { send('route:' + i); $('sheet').classList.remove('on'); };
    list.appendChild(b);
  });
}

let profileKey = '';
function paintProfile() {
  const p = S.profile || [];
  const key = S.route + ':' + p.length;
  if (key !== profileKey && p.length > 1) {
    profileKey = key;
    const lo = Math.min(...p), hi = Math.max(...p), span = Math.max(hi - lo, 20);
    const pts = p.map((h, i) => (i * 330 / (p.length - 1)).toFixed(1) + ' ' + (40 - (h - lo) / span * 34).toFixed(1));
    $('pLine').setAttribute('d', 'M' + pts.join(' L'));
    $('pFill').setAttribute('d', 'M' + pts.join(' L') + ' L330 44 L0 44 Z');
  }
  const x = Math.max(0, Math.min(1, S.at || 0)) * 330;
  $('pDone').setAttribute('width', x);
  $('pAt').setAttribute('x1', x); $('pAt').setAttribute('x2', x);
}

function paintNumbers() {
  all('.clock').forEach(c => c.textContent = new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }));
  if (!S) return;
  const fresh = linkLive();
  const w3 = samples.length ? samples.reduce((a, s) => a + s[1], 0) / samples.length : 0;
  const z = zoneOf(w3);
  const dash = v => fresh && S.on ? v : '--';
  $('vW').textContent = dash(Math.round(w3));
  $('vW').style.color = w3 > 0 ? ZONES[z] : 'var(--ink)';
  $('zName').textContent = 'Z' + (z + 1);
  $('zName').style.color = ZONES[z];
  all('#zBar span').forEach((s, i) => s.style.background = i <= z && w3 > 0 ? ZONES[i] : '#1C222A');
  $('uSpd').textContent = S.imp ? 'MPH' : 'KM/H';
  $('vSpd').textContent = dash(S.spd.toFixed(1));
  $('vRpm').textContent = dash(Math.round(S.rpm));
  $('vGr').textContent = dash(S.grade.toFixed(1) + '%');
  $('vGr').style.color = S.grade >= 5 ? '#FB923C' : S.grade <= -2 ? '#38BDF8' : 'var(--ink)';
  $('vHr').textContent = S.hr > 0 ? dash(Math.round(S.hr)) : '--';
  if (S.title !== undefined) {
    $('rTitle').textContent = S.title.toUpperCase();
    $('rDist').textContent = S.dist.toFixed(1) + ' / ' + S.len.toFixed(1) + (S.imp ? ' mi' : ' km');
    paintProfile();
  }
  if (S.wo) paintWorkout(w3);
}

function paintWorkout(w3) {
  const wo = S.wo, steps = wo.steps, ftp = S.ftp || 200;
  const st = steps[wo.i];
  if (!st) return;
  const free = st[3] === 1 || wo.tgt < 0;
  const col = free ? '#94A3B8' : ZONES[zoneOf(wo.tgt)];
  $('wBar').style.background = col;
  $('wStep').textContent = (st[4] || ('Step ' + (wo.i + 1))).toUpperCase();
  $('wLeft').textContent = mmss(wo.left);
  $('wTgt').textContent = free ? 'FREE' : Math.round(wo.tgt);
  $('wPct').textContent = free ? 'Ride the road' : Math.round(wo.tgt / ftp * 100) + '% of FTP · ' + Math.round(ftp) + ' W FTP';
  $('wW').textContent = Math.round(w3);
  const off = free ? 0 : Math.abs(w3 - wo.tgt) / Math.max(wo.tgt, 1);
  $('wW').style.color = free ? 'var(--ink)' : off <= 0.05 ? '#34D399' : off <= 0.10 ? '#FBBF24' : '#F87171';
  $('wR').textContent = Math.round(S.rpm);
  $('wH').textContent = S.hr > 0 ? Math.round(S.hr) : '--';
  const nx = steps[wo.i + 1];
  $('wNext').textContent = nx ? 'NEXT · ' + (nx[4] || 'Step ' + (wo.i + 2)).toUpperCase() : 'LAST STEP';
  const total = steps.reduce((a, s) => a + s[0], 0);
  const done = steps.slice(0, wo.i).reduce((a, s) => a + s[0], 0) + wo.in;
  $('wTime').textContent = mmss(done) + ' / ' + mmss(total);
  const box = $('wBlocks');
  const key = wo.name + ':' + steps.length;
  if (box.dataset.key !== key) {
    box.dataset.key = key;
    box.textContent = '';
    const top = Math.max(1.2, ...steps.map(s => Math.max(s[1], s[2])));
    steps.forEach(s => {
      const e = document.createElement('span');
      const h = s[3] ? 0.3 : Math.max(s[1], s[2]) / top;
      e.style.cssText = `flex:${s[0]} 1 0;height:${Math.max(8, h * 100)}%;background:${s[3] ? '#2A313B' : ZONES[zoneOf(s[1] * ftp)]}`;
      box.appendChild(e);
    });
    const ph = document.createElement('span');
    ph.id = 'wHead';
    ph.style.cssText = 'position:absolute;top:-4px;bottom:0;width:2px;background:#fff;border-radius:1px';
    box.appendChild(ph);
  }
  $('wHead').style.left = (total > 0 ? done / total * 100 : 0) + '%';
}
setInterval(() => { paintNumbers(); paintControls(); }, 1000);

// ---- Connect screen: is the game there? ----
$('foundHost').textContent = location.host;
setInterval(() => {
  const ok = linkLive();
  $('foundDot').style.background = ok ? 'var(--ok)' : '#4B5563';
  $('foundText').textContent = ok ? 'Found Veloverse on this Wi-Fi' : 'Looking for Veloverse…';
}, 500);

let deferredPrompt = null;
if ('serviceWorker' in navigator) {
  navigator.serviceWorker.register('sw.js').catch(() => {});
}
window.addEventListener('beforeinstallprompt', e => {
  e.preventDefault();
  deferredPrompt = e;
  $('btnInstall').style.display = 'inline-flex';
});
$('btnInstall').onclick = async () => {
  if (!deferredPrompt) return;
  deferredPrompt.prompt();
  await deferredPrompt.userChoice;
  deferredPrompt = null;
  $('btnInstall').style.display = 'none';
};
paintSensors();
</script>
</body>
</html>
)HTML";

static const char* const PhoneBridgeManifest = R"JSON({
  "name": "Veloverse Bike Computer",
  "short_name": "Veloverse",
  "start_url": "./",
  "scope": "./",
  "display": "standalone",
  "background_color": "#000000",
  "theme_color": "#000000",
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
  <rect width="192" height="192" rx="40" fill="#000000"/>
  <circle cx="58" cy="126" r="28" fill="none" stroke="#FFAD50" stroke-width="10"/>
  <circle cx="134" cy="126" r="28" fill="none" stroke="#FFAD50" stroke-width="10"/>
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

#if WITH_PHONE_BRIDGE
// The few places where Winsock and POSIX sockets differ.
#if PLATFORM_WINDOWS
using FSocketHandle = SOCKET;
constexpr FSocketHandle NoSocket = INVALID_SOCKET;
constexpr int SendFlags = 0;
constexpr int ShutBoth = SD_BOTH;
bool Valid(FSocketHandle S) { return S != INVALID_SOCKET; }
void CloseSocket(FSocketHandle S) { closesocket(S); }
int WaitReadable(pollfd* Fds, int Count, int Milliseconds) { return WSAPoll(Fds, static_cast<ULONG>(Count), Milliseconds); }
#else
using FSocketHandle = int;
constexpr FSocketHandle NoSocket = -1;
constexpr int SendFlags = MSG_NOSIGNAL;
constexpr int ShutBoth = SHUT_RDWR;
bool Valid(FSocketHandle S) { return S >= 0; }
void CloseSocket(FSocketHandle S) { close(S); }
int WaitReadable(pollfd* Fds, int Count, int Milliseconds) { return poll(Fds, static_cast<nfds_t>(Count), Milliseconds); }
#endif

// A slow or silent phone gives up its turn after this long.
void SetPatience(FSocketHandle S, int Seconds)
{
#if PLATFORM_WINDOWS
	const DWORD Wait = static_cast<DWORD>(Seconds) * 1000;
#else
	const timeval Wait{Seconds, 0};
#endif
	setsockopt(S, SOL_SOCKET, SO_RCVTIMEO, reinterpret_cast<const char*>(&Wait), sizeof(Wait));
	setsockopt(S, SOL_SOCKET, SO_SNDTIMEO, reinterpret_cast<const char*>(&Wait), sizeof(Wait));
}

// How likely a phone can reach an address: a private LAN one is best, a container's or VM's worst.
int RankAddress(uint32 Ip, bool bVirtual)
{
	const bool bPrivate = (Ip >> 24) == 10 || (Ip >> 16) == 0xC0A8 || (Ip >> 20) == 0xAC1;
	const bool bLinkLocal = (Ip >> 16) == 0xA9FE;
	return bVirtual || bLinkLocal ? 0 : (bPrivate ? 2 : 1);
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
		const int Rank = RankAddress(Ip, bVirtual);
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
#else
// The adapters' own IPv4 addresses, best first. Hyper-V's, WSL's and other virtual adapters come
// last: a phone can't reach them.
static FString BestInterfaceIp()
{
	std::vector<uint8> Room(16 * 1024);
	auto List = [&Room] { return reinterpret_cast<IP_ADAPTER_ADDRESSES*>(Room.data()); };
	const ULONG Flags = GAA_FLAG_SKIP_ANYCAST | GAA_FLAG_SKIP_MULTICAST | GAA_FLAG_SKIP_DNS_SERVER;
	ULONG Size = static_cast<ULONG>(Room.size());
	ULONG Result = GetAdaptersAddresses(AF_INET, Flags, nullptr, List(), &Size);
	for (int Tries = 0; Result == ERROR_BUFFER_OVERFLOW && Tries < 3; ++Tries)
	{
		Room.resize(Size);
		Result = GetAdaptersAddresses(AF_INET, Flags, nullptr, List(), &Size);
	}
	if (Result != NO_ERROR)
	{
		return FString();
	}
	FString Best;
	int BestRank = -1;
	for (const IP_ADAPTER_ADDRESSES* It = List(); It; It = It->Next)
	{
		if (It->OperStatus != IfOperStatusUp || It->IfType == IF_TYPE_SOFTWARE_LOOPBACK)
		{
			continue;
		}
		const FString Names = FString(It->FriendlyName) + TEXT(" ") + FString(It->Description);
		const bool bVirtual = Names.Contains(TEXT("virtual")) || Names.Contains(TEXT("vEthernet")) ||
		                      Names.Contains(TEXT("VMware")) || Names.Contains(TEXT("Hyper-V"));
		for (const IP_ADAPTER_UNICAST_ADDRESS* Each = It->FirstUnicastAddress; Each; Each = Each->Next)
		{
			if (!Each->Address.lpSockaddr || Each->Address.lpSockaddr->sa_family != AF_INET)
			{
				continue;
			}
			const in_addr& Address = reinterpret_cast<const sockaddr_in*>(Each->Address.lpSockaddr)->sin_addr;
			const int Rank = RankAddress(ntohl(Address.s_addr), bVirtual);
			char Buf[INET_ADDRSTRLEN] = {};
			if (Rank > BestRank && inet_ntop(AF_INET, &Address, Buf, sizeof(Buf)))
			{
				Best = UTF8_TO_TCHAR(Buf);
				BestRank = Rank;
			}
		}
	}
	return Best;
}
#endif
#endif // WITH_PHONE_BRIDGE

// The address a phone on the same network can reach. The route to a public address names the
// LAN interface; with no default route (offline, or a VPN or firewall in the way) the
// interfaces themselves are listed. "localhost" only when there is no network at all.
FString DetectLanIp()
{
#if PLATFORM_WINDOWS
	// Winsock starts once, before the bridge's first socket, and stays for the life of the game.
	static WSADATA Winsock;
	static const int Started = WSAStartup(MAKEWORD(2, 2), &Winsock);
	if (Started != 0)
	{
		UE_LOG(LogTemp, Warning, TEXT("PHONE BRIDGE: Winsock didn't start (%d)"), Started);
		return TEXT("localhost");
	}
#endif
#if WITH_PHONE_BRIDGE
	const FSocketHandle Fd = socket(AF_INET, SOCK_DGRAM, 0);
	if (Valid(Fd))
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
					CloseSocket(Fd);
					return UTF8_TO_TCHAR(Buf);
				}
			}
		}
		CloseSocket(Fd);
	}
	const FString FromInterfaces = BestInterfaceIp();
	if (!FromInterfaces.IsEmpty())
	{
		return FromInterfaces;
	}
#endif
	return TEXT("localhost");
}

#if WITH_PHONE_BRIDGE
// The bridge's own certificate and key, as PEM text: the ones saved for this address, or new ones.
// Files are read and written here and not by OpenSSL, which on Windows can't share the game's FILE*
// or be sure of a path that isn't ASCII.
static bool EnsureBridgeCert(const FString& LanIp, TArray<uint8>& OutCert, TArray<uint8>& OutKey)
{
#if PLATFORM_WINDOWS
	const FString Dir = FRideProfile::Folder();
#else
	FString Home = FPlatformMisc::GetEnvironmentVariable(TEXT("HOME"));
	if (Home.IsEmpty())
	{
		Home = TEXT("/tmp");
	}
	const FString Dir = FPaths::Combine(Home, TEXT(".config/Veloverse"));
#endif
	IFileManager::Get().MakeDirectory(*Dir, true);
	const FString CertF = FPaths::Combine(Dir, TEXT("bridge_cert.pem"));
	const FString KeyF = FPaths::Combine(Dir, TEXT("bridge_key.pem"));
	const FString IpF = FPaths::Combine(Dir, TEXT("bridge_ip.txt"));
	FString SavedIp;
	if (IFileManager::Get().FileExists(*CertF) && IFileManager::Get().FileExists(*KeyF) &&
	    FFileHelper::LoadFileToString(SavedIp, *IpF) && SavedIp.TrimStartAndEnd() == LanIp &&
	    FFileHelper::LoadFileToArray(OutCert, *CertF) && FFileHelper::LoadFileToArray(OutKey, *KeyF))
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
	BIO* CertText = BIO_new(BIO_s_mem());
	BIO* KeyText = BIO_new(BIO_s_mem());
	if (bSigned && CertText && KeyText && PEM_write_bio_X509(CertText, Cert) == 1 &&
	    PEM_write_bio_PrivateKey(KeyText, Pkey, nullptr, nullptr, 0, nullptr, nullptr) == 1)
	{
		auto Take = [](BIO* From, TArray<uint8>& To)
		{
			char* Data = nullptr;
			const long Size = BIO_get_mem_data(From, &Data);
			To = TArray<uint8>(reinterpret_cast<const uint8*>(Data), static_cast<int32>(Size));
		};
		Take(CertText, OutCert);
		Take(KeyText, OutKey);
		bWrote = FFileHelper::SaveArrayToFile(OutCert, *CertF) && FFileHelper::SaveArrayToFile(OutKey, *KeyF);
	}
	BIO_free(CertText);
	BIO_free(KeyText);
	X509_free(Cert);
	EVP_PKEY_free(Pkey);
	return bWrote;
}

// Gives the TLS context the certificate and key.
static bool UseBridgeCert(SSL_CTX* Ctx, const TArray<uint8>& CertText, const TArray<uint8>& KeyText)
{
	BIO* CertIn = BIO_new_mem_buf(CertText.GetData(), CertText.Num());
	BIO* KeyIn = BIO_new_mem_buf(KeyText.GetData(), KeyText.Num());
	X509* Cert = CertIn ? PEM_read_bio_X509(CertIn, nullptr, nullptr, nullptr) : nullptr;
	EVP_PKEY* Key = KeyIn ? PEM_read_bio_PrivateKey(KeyIn, nullptr, nullptr, nullptr) : nullptr;
	const bool bUsed =
	    Cert && Key && SSL_CTX_use_certificate(Ctx, Cert) == 1 && SSL_CTX_use_PrivateKey(Ctx, Key) == 1;
	X509_free(Cert);
	EVP_PKEY_free(Key);
	BIO_free(CertIn);
	BIO_free(KeyIn);
	return bUsed;
}

static FSocketHandle BindListenSocket(int32 StartPort, int32& OutPort, int32 MaxTries = 11)
{
	for (int32 Offset = 0; Offset < MaxTries; ++Offset)
	{
		const int32 Candidate = StartPort + Offset;
		const FSocketHandle Fd = socket(AF_INET, SOCK_STREAM, 0);
		if (!Valid(Fd)) return NoSocket;
		int One = 1;
#if PLATFORM_WINDOWS
		// There SO_REUSEADDR lets two programs share a port, so ask for it alone instead.
		setsockopt(Fd, SOL_SOCKET, SO_EXCLUSIVEADDRUSE, reinterpret_cast<const char*>(&One), sizeof(One));
#else
		setsockopt(Fd, SOL_SOCKET, SO_REUSEADDR, &One, sizeof(One));
#endif
		sockaddr_in Addr{};
		Addr.sin_family = AF_INET;
		Addr.sin_addr.s_addr = INADDR_ANY;
		Addr.sin_port = htons(static_cast<uint16_t>(Candidate));
		if (bind(Fd, reinterpret_cast<sockaddr*>(&Addr), sizeof(Addr)) == 0 && listen(Fd, 8) == 0)
		{
			OutPort = Candidate;
			return Fd;
		}
		CloseSocket(Fd);
	}
	return NoSocket;
}
#endif

// The ride's state for the phone's bike computer and the phone's commands back (PhoneLink.h's
// Veloverse::PhoneBridge): the game thread writes one and reads the other, the bridge thread the
// reverse.
FCriticalSection RemoteLock;
std::string RemoteState = "{}";
TArray<FString> RemoteCommands;
std::atomic<double> RemotePollWall{-100.0};
} // namespace

namespace Veloverse::PhoneBridge
{
void PublishState(const FString& Json)
{
	FTCHARToUTF8 Utf8(*Json);
	FScopeLock Guard(&RemoteLock);
	RemoteState.assign(Utf8.Get(), Utf8.Length());
}

TArray<FString> TakeCommands()
{
	FScopeLock Guard(&RemoteLock);
	return MoveTemp(RemoteCommands);
}

bool Watching() { return FPlatformTime::Seconds() - RemotePollWall.load() < 5.0; }
} // namespace Veloverse::PhoneBridge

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
#if WITH_PHONE_BRIDGE
	FSocketHandle ListenFd = NoSocket;
	FSocketHandle TlsListenFd = NoSocket;
	SSL_CTX* TlsCtx = nullptr;
#endif

	explicit FImpl(int32 InPort) : Port(InPort), LanIp(DetectLanIp())
	{
		Thread = FRunnableThread::Create(this, TEXT("VeloversePhoneBridge"), 0, TPri_BelowNormal);
	}

	virtual ~FImpl() override
	{
		bStop = true;
#if WITH_PHONE_BRIDGE
		if (Valid(ListenFd))
		{
			shutdown(ListenFd, ShutBoth);
			CloseSocket(ListenFd);
			ListenFd = NoSocket;
		}
		if (Valid(TlsListenFd))
		{
			shutdown(TlsListenFd, ShutBoth);
			CloseSocket(TlsListenFd);
			TlsListenFd = NoSocket;
		}
#endif
		if (Thread)
		{
			Thread->WaitForCompletion();
			delete Thread;
			Thread = nullptr;
		}
#if WITH_PHONE_BRIDGE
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
		RemotePollWall.store(FPlatformTime::Seconds());
		FString JsonStr = UTF8_TO_TCHAR(Body.c_str());
		TSharedPtr<FJsonObject> Root;
		TSharedRef<TJsonReader<>> Reader = TJsonReaderFactory<>::Create(JsonStr);
		if (FJsonSerializer::Deserialize(Reader, Root) && Root.IsValid())
		{
			const TArray<TSharedPtr<FJsonValue>>* Cmds = nullptr;
			if (Root->TryGetArrayField(TEXT("cmds"), Cmds) && Cmds)
			{
				FScopeLock Guard(&RemoteLock);
				for (const TSharedPtr<FJsonValue>& Val : *Cmds)
				{
					FString Cmd;
					if (Val.IsValid() && Val->TryGetString(Cmd) && Cmd.Len() <= 64 && RemoteCommands.Num() < 32)
					{
						RemoteCommands.Add(Cmd);
					}
				}
			}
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
			const bool bHasEvents = Root->TryGetArrayField(TEXT("events"), Events) && Events && Events->Num() > 0;
			if (!TrainerName.IsEmpty() || !StrapName.IsEmpty() || bHasEvents)
			{
				// Only a phone with a trainer or strap takes over the sensors: one that's just the
				// remote leaves the PC's own Bluetooth riding.
				LastSeenWall.store(FPlatformTime::Seconds());
			}
			if (bHasEvents)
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
		std::string State;
		{
			FScopeLock Guard(&RemoteLock);
			State = RemoteState;
		}
		OutJson = "{\"state\":" + State;
		if (!NextWrite.empty())
		{
			OutJson += ",\"write\":\"" + ToHex(NextWrite) + "\"";
		}
		OutJson += "}";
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
#if WITH_PHONE_BRIDGE
		ListenFd = BindListenSocket(Port, Port);
		if (Valid(ListenFd))
		{
			UE_LOG(LogTemp, Display, TEXT("PHONE BRIDGE: listening on http://%s:%d"), *LanIp, Port);
		}
		else
		{
			UE_LOG(LogTemp, Warning, TEXT("PHONE BRIDGE: bind/listen on HTTP ports %d..%d failed"), Port, Port + 10);
		}

		// In-process HTTPS (port 8443..8453) so Android Chrome Web Bluetooth works without a Python proxy.
		TArray<uint8> CertText, KeyText;
		if (EnsureBridgeCert(LanIp, CertText, KeyText))
		{
			TlsCtx = SSL_CTX_new(TLS_server_method());
			if (TlsCtx && UseBridgeCert(TlsCtx, CertText, KeyText))
			{
				TlsListenFd = BindListenSocket(HttpsPort, HttpsPort);
				if (Valid(TlsListenFd))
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

		if (!Valid(ListenFd) && !Valid(TlsListenFd))
		{
			return 0;
		}

		auto ServeClient = [this](FSocketHandle Client, bool bTls)
		{
			SetPatience(Client, 2);

			SSL* Ssl = nullptr;
			if (bTls)
			{
				Ssl = SSL_new(TlsCtx);
				if (!Ssl)
				{
					CloseSocket(Client);
					return;
				}
				SSL_set_fd(Ssl, static_cast<int>(Client));
				if (SSL_accept(Ssl) <= 0)
				{
					SSL_free(Ssl);
					CloseSocket(Client);
					return;
				}
			}

			std::string Req;
			char Buf[4096];
			size_t HeaderEnd = std::string::npos;
			size_t ContentLen = 0;
			while (Req.size() < 65536)
			{
				const int N = bTls ? SSL_read(Ssl, Buf, static_cast<int>(sizeof(Buf)))
				                   : static_cast<int>(recv(Client, Buf, sizeof(Buf), 0));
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
					const int Left = static_cast<int>(Resp.size() - Sent);
					const int W = bTls ? SSL_write(Ssl, Resp.data() + Sent, Left)
					                   : static_cast<int>(send(Client, Resp.data() + Sent, Left, SendFlags));
					if (W <= 0) break;
					Sent += static_cast<size_t>(W);
				}
			}
			if (Ssl)
			{
				SSL_shutdown(Ssl);
				SSL_free(Ssl);
			}
			CloseSocket(Client);
		};

		while (!bStop)
		{
			pollfd Pfds[2];
			int NFds = 0;
			int HttpIdx = -1, TlsIdx = -1;
			if (Valid(ListenFd))
			{
				HttpIdx = NFds;
				Pfds[NFds++] = {ListenFd, POLLIN, 0};
			}
			if (Valid(TlsListenFd))
			{
				TlsIdx = NFds;
				Pfds[NFds++] = {TlsListenFd, POLLIN, 0};
			}
			const int Ready = WaitReadable(Pfds, NFds, 250);
			if (Ready <= 0) continue;
			if (HttpIdx >= 0 && (Pfds[HttpIdx].revents & POLLIN))
			{
				const FSocketHandle Client = accept(ListenFd, nullptr, nullptr);
				if (Valid(Client)) ServeClient(Client, false);
			}
			if (TlsIdx >= 0 && (Pfds[TlsIdx].revents & POLLIN))
			{
				const FSocketHandle Client = accept(TlsListenFd, nullptr, nullptr);
				if (Valid(Client)) ServeClient(Client, true);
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
