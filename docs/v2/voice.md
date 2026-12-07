# Voice input (语音输入)

The composers (coordinator chat and thread lead) get a mic button when an administrator has
configured a speech-to-text channel in 管理 → 语音输入 and switched voice input on. Every
signed-in user can use it.

## Channels and the route

The admin keeps any number of **channels** (渠道): each has a name, a type (`openai`, `doubao`),
its own sealed API key, the models it offers, and the type's optional fields (OpenAI: base URL,
noise reduction, delay, transport). Voice input goes to one **route**: a channel and one of its
models. Everything lives in `at_settings["voice"]` as
`{enabled, route: {channel_id, model}, channels: [{id, name, type, models, sealed_key, key_last4,
base_url?, noise_reduction?, delay?, transport?}], updated_at}` (no SQL migration).

- The configuration saved before channels existed (top-level `sealed_key`, `model`, `base_url`…)
  is read as one channel named OpenAI (id `openai`) with the route pointing to it and `enabled`
  kept; the next save writes the new shape (`voice.Settings.UnmarshalJSON`).
- Rules (`internal/voice/settings.go`): a new channel needs a key and becomes the route if there
  is none; the type can't change; the routed channel can't be deleted (409) and its routed model
  can't be removed (422); switching on needs a route to an existing channel with a key and a
  model it lists (422); a saved key is only ever sent to the address it was saved for (changing
  an OpenAI channel's base URL, or testing against another one, needs the key typed again).
- Types are providers (`internal/voice/provider.go`): `Provider` (`Info` — name, preset models,
  default model, transports, the optional fields it uses, the composer's languages; `Normalize`;
  `Test`; `Open` — the relay upstream) registered in one map. A provider that the browser can
  reach directly also implements `Direct` (`Mint`, `ConnectURL`); `POST /api/voice/session` works
  only for those. `Upstream` is one relayed recording (`Start`, `Audio`, `Commit`, `Next`,
  `Close`); `relay.go` keeps the timing, rate and size limits for every type.

Two transports (OpenAI channels: 连接方式; Doubao is relay only):

- **经服务器中转** (`relay`, default). The browser streams microphone audio to the control plane
  over a WebSocket (`GET /api/voice/stream`) and the control plane relays it to the routed channel
  with its sealed key. The browser only ever talks to this site.
- **浏览器直连 OpenAI** (`webrtc`, optional; lower latency). The control plane mints a short-lived
  client secret and the browser connects to OpenAI itself over WebRTC. Needs the browser to reach
  `api.openai.com` (and UDP for WebRTC).

Why relay is the default: in production the key worked (测试 succeeded, `/api/voice/session` 200)
and the whole WebRTC flow worked from our server's network, but a user's browser spun forever —
their network path to OpenAI (proxy, region, blocked UDP) didn't work, and the SDP `fetch` had no
timeout. Relaying removes the browser → OpenAI leg, and every connect step now has a 10 s limit.

## Provider: OpenAI Realtime transcription

Checked against developers.openai.com (realtime transcription and WebSocket guides) on
2026-11-16/17:

- Model: `gpt-realtime-whisper` (streaming speech-to-text for realtime transcription sessions;
  $0.017/min). The admin can set another model id (`gpt-live-transcribe`, `gpt-4o-transcribe`, …).
- Session object (the same for both transports): `{"type": "transcription", "audio": {"input": {
  "format": {"type": "audio/pcm", "rate": 24000}, "noise_reduction": {"type": "near_field"} | null,
  "transcription": {"model", "language"?, "delay"?}, "turn_detection": null}}}`.
  - `gpt-realtime-whisper`: turn detection must be `null` (no VAD), `prompt` is not supported,
    `delay` (`minimal|low|medium|high|xhigh`) is supported only by this model.
  - `gpt-live-transcribe` / `gpt-transcribe` take `languages: [code]` instead of `language` (don't
    send both); older transcribe models get `server_vad`.
- Relay (server side): `wss://api.openai.com/v1/realtime?intent=transcription` (no `model` in
  the URL: "the model-based URL creates a conversation session that doesn't accept the
  transcription update"), header `Authorization: Bearer <API key>` plus
  `OpenAI-Safety-Identifier: <hash of the user id>`; send `session.update` with the session
  object, wait for `session.updated`; audio as `input_audio_buffer.append` (`audio` = base64
  PCM16), `input_audio_buffer.commit` at the end of each utterance.
- Direct: `POST {base}/realtime/client_secrets` with the platform key, body
  `{"expires_after": {"anchor": "created_at", "seconds": 120}, "session": <session object>}` →
  `{"value": "ek_…", "expires_at", "session": {"id"}}`; then `POST {base}/realtime/calls` with the
  SDP offer, `Authorization: Bearer <client secret>`, `Content-Type: application/sdp`; events on
  the data channel `oai-events`.
- Events used: `conversation.item.input_audio_transcription.delta` (`item_id`, `delta`),
  `…completed` (`item_id`, `transcript`), `…failed`, `input_audio_buffer.committed` (`item_id`),
  `error`. Completions of different turns may arrive out of order: matched by `item_id`.

## Provider: Doubao (Volcengine) streaming ASR

Checked with a real key (2026-12, `internal/voice/doubao.go`, `doubao_proto.go`):

- Endpoint `wss://openspeech.bytedance.com/api/v3/sauc/bigmodel_async` (realtime dictation).
  Headers `X-Api-Key: <key>` (new console: no app id / access token), `X-Api-Resource-Id: <model>`,
  `X-Api-Connect-Id: <uuid>`; the handshake answers `X-Tt-Logid`, logged as the session id.
- Models are resource ids: `volc.seedasr.sauc.duration` (Seed-ASR 2.0 小时版, default),
  `volc.seedasr.sauc.concurrent`, `volc.bigasr.sauc.duration`, `volc.bigasr.sauc.concurrent`. A
  model the account hasn't enabled is refused at the handshake with 403
  `{"error":"… requested resource not granted"}` → `voice_model_not_granted`
  ("豆包 账号没有开通这个模型").
- Binary frames: `[0x11, type<<4|flags, serialization<<4|compression, 0]`, then (flags&1) a 4-byte
  sequence, a 4-byte big-endian size and the payload; error packets carry a 4-byte code and a
  size + message instead. We send gzip everywhere: the full request
  `{"user":{"uid":<SafetyID>},"audio":{"format":"pcm","rate":16000,"bits":16,"channel":1,"codec":"raw"},
  "request":{"model_name":"bigmodel","enable_itn":true,"enable_punc":true,"show_utterances":true,"result_type":"full"}}`
  (its first response = session accepted = `ready`), then 16 kHz PCM16 packets (the browser's
  24 kHz resampled 3:2 by linear interpolation, 100 ms per packet), the last with flags 2; the
  final response has flags 2/3.
- Error codes: 45000001 参数无效, 45000002 空音频 (a session finished without audio counts as an
  empty result), 45000081 等包超时, 55000031 繁忙 and 45000292 配额/并发超限 (`voice_busy`).
- No language choice (automatic Chinese/English): the type lists no languages, so
  `/api/voice/config` returns `languages: []` and the composer offers 自动 only.
- Events: responses carry the whole transcript so far (`result.utterances[]` with `definite`).
  Each utterance is an item (`doubao<session>_<index>`): growing text is sent as a `delta` of the
  new suffix, a definite utterance as `completed` with the full text, and text Doubao rewrote (not
  an extension of what was sent) as `completed` at once — the browser replaces an item on every
  `completed`, so later revisions still land. Partial text always ends in punctuation (seen with a
  real key: "Shall." → "Shall I say that?" → "Shall I say that she."), so partials are compared and
  sent without trailing punctuation (`unicode.IsPunct` / spaces); only the definite or final text
  brings it. The browser needs no change.
- Commits: Doubao has its own VAD but can only be made to finalize by the last packet, so `ready`
  says `client_commits: true` and every browser commit finishes the current Doubao session (last
  packet, wait up to 8 s for the final response, then all its items are `completed`); the next
  audio opens a new session. The composer counts a commit as answered by some item's first
  `completed`; a commit that brings none (nothing recorded since, or every item already
  completed) is answered like OpenAI's empty commit, `{"type":"error","error":{"code":
  "input_audio_buffer_commit_empty"}}`, which the composer takes silently — without it stopping
  would wait out its 4 s.
- Test (管理 → 测试): open a session, send 100 ms of silence as the last packet, pass on the final
  response.

## Server

| Route | Who | What |
| --- | --- | --- |
| `GET /api/admin/voice` | admin | `{enabled, route, usable, channels: [{id, name, type, models, key_set, key_last4, base_url, noise_reduction, delay, transport, usable}], types: [{type, name, models: [{id, name}], default_model, transports, options}], updated_at}`, never a key |
| `PUT /api/admin/voice` | admin | `{enabled, route: {channel_id, model}}`: switch on/off and route |
| `POST /api/admin/voice/channels` | admin | `{name?, type, models?, api_key, base_url?, noise_reduction?, delay?, transport?}` → the settings; `api_key` is write-only (sealed with the SecretBox) |
| `PUT /api/admin/voice/channels/{id}` | admin | same body, `api_key` omitted keeps the saved key; `type` can't change |
| `DELETE /api/admin/voice/channels/{id}` | admin | 409 `voice_channel_in_use` while routed |
| `POST /api/admin/voice/test` | admin | `{channel_id?, type, model?, api_key?, base_url?, …}` → `{ok, model, latency_ms}`: the type's `Test` (OpenAI: mint a 10 s client secret; Doubao: a short session) with the typed key or the saved key of `channel_id` (10/min) |
| `GET /api/voice/config` | user | `{enabled, provider (the routed channel's type), transport, languages}`; disabled/unusable → `enabled: false`, no mic anywhere |
| `GET /api/voice/stream` | user | the relay WebSocket (below) |
| `POST /api/voice/session` | user | direct mode (types with `Direct` only, else 409 `voice_no_direct`): `{language}` → `{client_secret, expires_at, connect_url, transport: "webrtc", model, client_commits}`; 20/min per user |

### Relay (`internal/voice/relay.go`, `internal/httpapi/voice_stream.go`)

- Auth: the session cookie, and the CSRF token as the subprotocol `csrf.<agent_teams_csrf>` next
  to `agent-teams-voice` (browsers can't set headers on a WebSocket; the token stays out of URLs
  and logs). coder/websocket's Origin check rejects cross-site pages. 401 / 403 / 422 (language)
  are answered before the upgrade; everything after it is a fatal JSON message plus a close, so
  the browser can show the reason.
- Limits: 20 streams per user per minute; 2 at the same time (Valkey slot keys, shared by all
  console replicas, expiring after 6 minutes); 5 minutes per recording; 30 s without a message
  from the browser; 64 KiB per message; audio may not run more than 10 s ahead of real time,
  counted from Accept (the browser records while the relay connects and sends that audio, at
  most 8 s, right after `ready`); one 10 s deadline from Accept for dialing the upstream and
  starting its session (OpenAI: `session.updated`; Doubao: the first response) together (it used to be 10 s each, up to 20 s, while the browser gives up
  after 10 s). A dial or handshake over the deadline is a fatal `voice_timeout`.
- Connecting before ready: the browser opens the socket at the click, in parallel with the
  microphone, and starts recording once the microphone is open; frames arriving before `ready`
  are buffered in the browser, not here.
- Browser → server: binary frames of 24 kHz mono PCM16 little-endian (≈100 ms), `{"type":"commit"}`,
  `{"type":"stop"}`. Server → browser: `{"type":"ready","model","client_commits","max_seconds"}`,
  then the transcript events (OpenAI's reduced, Doubao's translated) as `type/item_id/delta/transcript/error{code,message}`
  (anything else is dropped; the key is replaced by `***` in messages), and
  `{"type":"error","fatal":true,"error":{"code","message"}}` before it closes.
- Never logged: audio, transcripts, the key. Audit: `voice_stream_start` once the browser got
  `ready` (`channel_id`, `type`, `model`, `language`, `dial_ms`: dialing the upstream incl.
  DNS/TCP/TLS/upgrade, `handshake_ms`: `Upstream.Start`), `voice_stream_stop` (`seconds` since
  Accept, `audio_seconds`, `commits`, `reason`, the upstream session id — OpenAI session, Doubao
  log id — as the target; on a failed dial or handshake also `dial_ms` /
  `handshake_ms`). Logs: `voice: relay ready` (info, `dial_ms`, `handshake_ms`, `setup_ms`),
  `voice: relay dial failed` / `voice: relay handshake failed` (warn).

The saved key is only ever sent to the base URL it was saved with, so a changed address can't
redirect it to another host; an upstream error message is stripped of the key before it is logged
or returned. Other audit actions: `voice_settings_change` (`action` route/create/update/delete,
`channel_id`, `type`, `key_changed`, the route), `voice_test` (`channel_id`, `type`, `model`, `ok`,
`latency_ms`), `voice_session` (never the key or the secret). Upstream errors (test, mint, relay
dial) are described once (`voice.Describe`): 502 `voice_key_rejected` / `voice_model_not_granted`
/ `voice_upstream` / `voice_unreachable`, 503 `voice_busy`.

## Web

`lib/voice/`: `controller.ts` (state machine idle → connecting → recording → stopping, transcript,
client VAD), `relay.ts` (default transport), `pcm.ts` (AudioWorklet capture, `Resampler` to
24 kHz with a box filter, `toPcm16`, `Framer` for 100 ms frames), `openai.ts` (shared types and
the WebRTC transport), `audio.ts` (microphone, device list, level meter), `transcript.ts`.
`components/app/voice/`: `VoiceButton`, `VoiceMenu`, `VoiceOverlay`, `useVoiceInput`.

- Mic button: click toggles (with 按住录音 the button or Alt+M/⌥M is held). While active it is a
  blue mic on a light-blue circle and a click always ends it: cancels while connecting (spinner
  ring, "正在连接…点击取消"), stops while recording ("点击停止"), stops waiting for the last words
  while stopping. Esc stops.
- Speech is inserted at the cursor (replacing a selection); partial text is grey until its
  `completed` event; the box is read-only while recording; sending stops first and waits up to
  4 s for the last transcript. Client VAD: 800 ms of quiet after speech, or 20 s of talking,
  commits; stopping commits once more and waits for that commit's transcript. With the relay the
  buffered audio is flushed before each commit and `stop` is sent after it. The controller stops
  by itself 3 s before the server's `max_seconds`.
- Starting: a click opens the microphone and connects at the same time (relay: the WebSocket;
  direct: the mint, the WebRTC offer needs the track so it follows the microphone). With the
  relay, recording starts as soon as the microphone is open (button 录音中, level moving), before
  the server's `ready`: `relay.ts` buffers frames in order (at most 8 s, `MAX_BUFFER_BYTES`; beyond
  that the oldest are dropped with one notice) and sends them first once `ready` comes, then live
  frames. Commits made before `ready` (client VAD, or a stop) wait for `ready` and their audio (and
  are dropped if `ready` says `client_commits: false`, a server-VAD model); a
  stop before `ready` waits for it (still within the connect timeout) before the final commit and
  `stop`; a cancel before `ready` drops everything. A connection that fails after recording
  started ends in error with the reason and releases the microphone; so does a connection that
  drops after `ready` while the microphone is still opening (a microphone that opens after that,
  or after any error, is closed, never turned into a recording). `max_seconds` is known from
  `ready` on.
- Timeouts: the microphone (permission prompt included) has 15 s (`MIC_TIMEOUT`): "麦克风 15 秒内
  没有打开，请检查浏览器的权限弹框或麦克风设备". Connecting has 10 s (`CONNECT_TIMEOUT`) counted
  from when connecting starts, neither eaten nor extended by the microphone wait: the relay's
  socket must get `ready` within 10 s of being opened ("连不上语音服务：10 秒内没有连上"), or it
  rejects earlier with the server's reason (e.g. "连不上语音服务：OpenAI 拒绝了 API Key"); direct
  mode bounds the mint by 10 s and aborts the SDP `fetch` and the data-channel wait 10 s after
  the offer.
- Timings: each recording logs `[voice] timings {outcome, transport, mic, ws_open, ready,
  first_frame, first_commit, first_text}` with `console.debug` (ms since the click) once it is up
  (or failed) and again when it stops, to see which step is slow.
- Menu: 麦克风 rows with exactly one checked (Chrome's `default` pseudo device becomes
  "系统默认（<name>）", `communications` is dropped, duplicates merged by group and name; a saved
  microphone that is gone falls back to 系统默认; before permission the rows are "麦克风 N"
  placeholders with 允许; refreshed on `devicechange`), a 语言 row that opens a searchable list
  in place, and 按住录音 with a switch (only the switch toggles it, not a click elsewhere on the
  row). Default (nothing saved, or an invalid value) is click mode. Preferences:
  `localStorage["voice-prefs:v2:<user id>"]`; the old `voice-prefs:<user id>` entry is migrated
  once, keeping microphone and language but back to click mode. Every composer on the page (and
  other tabs) follows a change at once, and the signed-in user's prefs apply from the first render.
- Dev: the Vite proxy forwards WebSockets (`ws: true`), so the relay works under `npm run dev`.

## Verification

- Go: `internal/httpapi/voice_stream_test.go` against a fake OpenAI WebSocket (key, URL,
  safety id, session.update body, audio bytes, events reduced and key-free, CSRF/Origin/auth,
  limits, idle, max duration, silent upstream, rejected key, audit, the shared dial + handshake
  deadline, `dial_ms`/`handshake_ms`, a buffered 10.5 s burst after a 1 s dial allowed and a
  flood still `voice_too_fast`), and `TestVoiceStreamDoubao` against the fake Doubao
  (`internal/voice/doubaotest`): ready, deltas, commit → completed, 16 kHz audio received, a model
  not enabled; `voice_test.go`: channel CRUD, route, 409 on deleting the routed channel, the old
  configuration; `internal/voice`: `settings_test.go` (migration, rules), `doubao_proto_test.go`
  (frames, errors, resampling, event translation), `doubao_test.go` (test call, upstream sessions
  and commits), `openai_test.go`.
- Web: `src/__tests__/voice-relay.test.ts` (resampling/framing math, relay with a fake socket,
  timeouts, cancel while connecting, the socket opening before the microphone, buffered frames
  sent in order before live ones and commits, the 8 s cap, stop/cancel before ready, refusal
  after recording started, the 15 s microphone timeout, device list, menu, button) and
  `voice.test.ts` (minting while the microphone opens).
- Startup, locally (2026-11-19, real server handler + fake OpenAI + Chromium fake microphone),
  click → recording / → first audio at the server: baseline 0.07 / 0.14 s (before: 0.08 /
  0.14 s); session.updated 3 s late 0.09 / 3.04 s, the audio from 0.09 s on delivered (before:
  3.08 / 3.15 s); session.updated 4 s late 0.09 / 4.04 s, the fake received 7.73 s of audio for
  7.70 s from microphone open to stop + tail (before: 4.09 / 4.16 s, 3.76 s received, the first
  4 s lost); microphone 2 s late 2.08 / 2.14 s; microphone 20 s late: error at 15 s with
  the microphone advice (before: recording at 20 s, unbounded); upstream 12 s late: recording at
  0.09 s, error at 10.0 s (before: error at 10.1 s). First text depends on the client VAD: with
  pauses the first commit came 0.8 s after the first phrase (2.3 s); with continuous sound
  (level always ≥ `SPEECH_LEVEL`) only after `MAX_UTTERANCE_MS`, 20.1 s.
- Real browser, locally: Chromium with a fake microphone (440 Hz tone bursts) → Vite → atctl →
  `/api/voice/stream` → fake OpenAI; three utterances committed by the client VAD, the fake
  measured 24 kHz audio at the right pitch and the transcripts landed in the coordinator composer;
  with OpenAI down the button showed "连不上语音服务：服务器连不上 OpenAI" within 0.3 s.
- Not yet run against real OpenAI over the relay: production check script in the commit that
  added it (connect with the key, `session.update`, expect `session.updated`, send 1 s of audio,
  commit, expect `input_audio_buffer.committed`). If OpenAI answers the transcription update
  differently than documented, the relay reports `voice_timeout` within 10 s.
