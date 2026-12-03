# 4. Inbound calls: someone calls the company

Every step from the caller pressing "call" to an agent saying hello: what each part of the system does, and how long it may take. The examples use a customer-care line, but every step is configured per organisation, per number and per queue.

## 4.1 The journey

```
Caller dials 0709 000 200
 │
 ▼
[1] Carrier → SIP INVITE on our trunk to DID +254709000200 → Kamailio → an Asterisk node     (0 s)
 │      Kamailio: which organisation owns this DID? is the source a known carrier?
 ▼
[2] callcenter: inbound route for that DID → are we open?
 │      ├── closed / holiday → after-hours message → voicemail / on-call group / another number
 │      └── open ↓
 ▼
[3] Greeting + menu (IVR)                                                                (~8–15 s)
 │      "For sales press 1, support 2, billing 3, an agent 0"
 │      may also ask the connected system first (e.g. "enter your account number")
 ▼
[4] Queue (e.g. "Support")
 │      position announcements, hold music, "press 1 for a call back"
 │      ├── press 1 → call-back request saved → caller hangs up
 │      ├── waited longer than the maximum → queue voicemail or overflow queue
 │      └── agent free ↓
 ▼
[5] callcenter picks an agent (strategy) → rings all of their devices
 │      contact lookup through the organisation's connectors → ringing card          (target < 1 s)
 ▼
[6] Agent answers on any device → talk, recorded from the first second (if the org records)
 ▼
[7] Hang up → after-call work (outcome + notes) → written back to the connected system
 ▼
[8] Call record closed, recording archived, webhook call.ended sent, history in reports
```

Routes do not have to end in a queue. An inbound route can go straight to an extension (a direct line), a ring group, a menu, voicemail, an outside number, or an **external decision**: `callcenter` asks the company's own system where to send this caller (12 §12.4). For example, "send customers in arrears to Collections, VIPs to their account manager, everyone else to the menu".

## 4.2 Step by step

### Step 1: the call arrives
- The carrier sends `INVITE sip:+254709000200@edge` with the caller's number in `From` / `P-Asserted-Identity`.
- Kamailio accepts it only from the carrier's known addresses, finds the organisation that owns the DID, and passes the call to a healthy Asterisk node.
- **Caller ID can be withheld or spoofed.** A number shown is a hint, not proof of identity (see 06).
- If the organisation's channel limit or the trunk's capacity is reached, the caller hears busy. Usage is on the wallboard, so this is visible before it happens.

### Step 2: are we open?
- Configured in Routing → "Are we open?": weekly hours, holidays, and where closed calls go.
- Public holidays for the organisation's country are pre-loaded each year and checked by an admin.
- Any route can be set to "always open" (e.g. an emergency or fraud line) and sent to an on-call group or an outside number.

### Step 3: greeting and menu
- Greetings are audio files uploaded by the organisation, or generated from text in the chosen language and voice. Several languages are supported per menu ("For English press 1, kwa Kiswahili bonyeza 2").
- Keys arrive as RFC 4733 DTMF events.
- A menu step may **collect digits and check them with a connected system** (an account, order, policy or patient number). The result decides the next step and identifies the caller before an agent picks up (06).
- Every key pressed is stored on the call (`ivr_path`, e.g. `2>1`), so reports show why people called.

### Step 4: waiting in the queue
- **Position announcement:** "You are caller number 3", every X seconds.
- **Call-back offer:** pressing 1 creates a `callback_requests` row (number, queue, time, position). The caller hears "we will call you back", and the request becomes an outbound task for the queue (05 §5.5).
- **Maximum wait:** after that many seconds, the caller goes to the queue's voicemail or an overflow queue.
- **Abandoned:** a caller who hangs up while waiting is an *abandoned call*. It counts against service level and appears in the queue's missed list so someone can call back.
- **Priority:** a route or a connected system can raise a caller's priority (e.g. VIP, repeat caller, an open emergency case).

### Step 5: ringing the agent (the critical second)

| Time | What happens |
|---|---|
| 0 ms | callcenter chooses agent 1003 and tells the Asterisk node to ring extension 1003 |
| ~10 ms | Kamailio forks to every registered device of 1003 and pushes to the sleeping phone app (03 §3.6) |
| ~20 ms | contacts checks the Redis cache for `+254712345678` |
| ≤ 300 ms | On a cache miss, the organisation's connectors are asked in order (hard timeout 300 ms; on timeout we show the number and fill in the name when the lookup finishes) |
| ~350 ms | The ringing card reaches the agent's open screens: name, the connected system's summary, the queue and the wait time |
| same time | The device rings (browser tone, or the phone's own call screen) |

If the agent does not answer within the ring time, `callcenter` moves on to the next agent and records "missed by 1003" (reported as a missed call per agent).

**Who sees the ringing card:** only the agent being rung. It appears on any Hub page.

### Step 6: talking
- Recording, if the organisation records, starts the moment the call is answered (07).
- The contact panel shows what the connector returns, filtered by the agent's permissions (06, 12). The **actions** the connector offers (create a ticket, book an appointment, send a payment request) are on the panel.
- The agent can hold, transfer, add people, park, send keys and take notes (07).

### Step 7: after-call work (wrap-up)
- The agent has N seconds (a setting) in "Wrap-up", during which the queue sends no new call.
- They pick an **outcome** and write notes. Outcomes are configured per queue: each profile brings its own list (12 §12.7). An outcome may ask for extra fields; for example "Promise to pay" asks for an amount and a date, and "Appointment booked" asks for a date and a clinic.
- Outcome, notes and fields are **written back** to the connected system if the connector has a write-back set up, and sent as the `call.outcome` webhook.

### Step 8: closing the record
- The call row gets its final timings, legs, result and recording reference.
- The recording archiver encrypts and stores the file (07 §7.7).
- `call.ended` goes out to live screens, reports and subscribed webhooks.

## 4.3 Edge cases and exactly what happens

| Situation | Behaviour |
|---|---|
| Caller withholds their number | Shown as "Withheld number". No lookup. If the menu collects an account number, that is used; otherwise the agent identifies the caller with verification questions (06). |
| Number matches several contacts (shared phone, family, a company switchboard) | Card shows "2 contacts use this number" and lists them; the agent picks one after verifying. |
| Agent has no device signed in | The extension is unreachable; the queue skips them; status shows "Offline". |
| Agent declines | The call goes back to the queue at its original place; logged as declined by 1003. |
| All agents busy for a long time | Wallboard alert; overflow to another queue if set; a supervisor can log extra agents in. |
| An Asterisk node fails | Calls on that node drop (callers can redial at once); new calls go to the other nodes. Waiting callers on other nodes keep their places, because queues live in callcenter. |
| A callcenter replica fails | Another replica takes over that node's ARI connection within seconds and rebuilds live state. Calls in progress keep their audio. |
| A connected system is down or slow | The card shows the number and "Details unavailable from <system>". The agent can retry. The call is not affected. |
| Same number calls 3 times in 10 minutes | Card badge "Called 3 times today"; optional priority boost. |
| Number on the organisation's watch list | Card shows the organisation's tag (e.g. "Fraud review") and hides details until verification. |
