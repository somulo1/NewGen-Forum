# 5. Outbound calls: the company calls someone

## 5.1 Four ways an outbound call starts

| Way | Who starts it | How |
|---|---|---|
| **Manual dial / click-to-call in Hub** | An agent types a number, or presses Call on a contact, a history row, a voicemail or a call-back | `POST /v1/calls` → checks → the agent's device places the call |
| **Click-to-call from a company system** | A user presses Call inside the company's CRM, loan system or helpdesk | That system calls our public API `POST /v1/calls` for the user's extension (12 §12.5). We ring the user's devices first, then the number. |
| **Call-back task** | The system gives a waiting call-back request to a free agent | Same as manual, started when the agent accepts the task |
| **Campaign** | An agent presses "Call the next one" (preview), or the dialer starts calls itself (progressive) | Preview: the agent's device. Progressive: callcenter rings the agent first, then the number. Campaigns can be created by an admin in Hub or **by a company system through the API** (12). |

## 5.2 Checks before any number is dialled (in this order)

Every outbound attempt goes through `callcenter` first, whoever starts it. It refuses with a clear message if a check fails, and logs the refusal.

1. **Permission:** the person has `calls.use` (plus `calls.campaigns.run` for campaigns). An API key must have the `calls.write` scope and act for an extension it is allowed to use.
2. **Number valid:** normalised to E.164 and matched against the organisation's **allowed destinations**: local mobile and landline by default; international, premium and short codes only if an admin enables them, per queue or per person.
3. **Do not call:** the number is not on the organisation's do-not-call list, and the connected system does not mark the contact "do not contact" (if the connector provides that flag).
4. **Calling hours:** within the hours set for this kind of call (e.g. collections Mon–Sat 08:00–18:00 local time, sales 09:00–19:00, none on public holidays). A time the contact asked for is always allowed.
5. **Contact frequency:** within the organisation's limits per contact (e.g. at most 3 attempts and 1 connected call per day). Limits come from the profile (12 §12.7), because some uses are regulated: debt collection in Kenya, for instance, is under scrutiny for harassment through repeated calls. The organisation's compliance team sets the final values.
6. **Not already in a call with this contact:** no two agents call the same person at once.
7. **Caller ID allowed:** the chosen "Call out as" number belongs to the organisation and is allowed for this queue or person.
8. **Spending and fraud limits:** within the organisation's daily minutes and spend caps and per-person rate limits (09 §9.7).

Only then is the call placed.

## 5.3 The call itself

```
Hub (agent 1001)                   callcenter                         Call engine                Carrier → contact
 │ POST /v1/calls {to, reason, as}─►│ checks 1–8, creates call row   │                          │
 │◄─────── 201 {call_id} ───────────│ (status "dialling")            │                          │
 │ device: INVITE (SIP/WSS) ──────────────────────────────────────────► Kamailio: auth, org,   │
 │                                   │◄── ARI StasisStart ─────────── │ Asterisk node            │
 │                                   │ matches call_id, picks trunk,  │                          │
 │                                   │ sets caller ID ───────────────►│ ──INVITE────────────────►│
 │◄──── live: ringing ───────────────│◄── ringing ────────────────────│ ◄──180 Ringing──────────│
 │◄──── live: talking, timer ────────│◄── answered ───────────────────│ ◄──200 OK───────────────│
```

- The engine accepts an outbound call from a device only if it matches a call row `callcenter` just approved. A device cannot get round the checks by sending SIP directly.
- **Trunk choice:** by destination, cost and health. If the first trunk fails with a network or carrier error, the next one is tried.
- **Ringback:** from the carrier as early media; the device plays its own tone if none arrives.
- Results stored on the call: `answered`, `no_answer` (rang out, usually 30–45 s), `busy`, `rejected`, `unreachable` (phone off or out of coverage), `failed` (network or trunk error), `cancelled` (the agent hung up first).

## 5.4 Campaigns

A campaign is a list of contacts to call for one purpose: overdue payments, appointment reminders, delivery confirmations, renewals, satisfaction surveys, sales follow-ups.

**Creating:**
- In Hub: pull a list from a connected system with a filter the connector offers (e.g. "loans 7–30 days overdue", "appointments tomorrow", "orders out for delivery"), or upload a file.
- Through the API: a company system creates the campaign and pushes targets, and can keep adding them while it runs (12 §12.5).
- The list is snapshotted at creation: contact reference, number and the fields to show.

**Rules per campaign:** queue or team, caller ID, calling window, maximum tries per contact, minimum gap between tries, which outcomes end the attempts (e.g. Paid, Confirmed, Wrong number, Do not call), and an optional script shown to the agent.

**Dialling modes:**

| Mode | How it works | When to use |
|---|---|---|
| **Preview** | The agent sees the next contact's details, then presses Call. | Sensitive calls where the agent prepares (collections, complaints). The default. |
| **Progressive** | When an agent becomes free, the dialer calls the next contact at once and connects the agent when they answer. One call per free agent. | High-volume reminders and confirmations. |
| **Predictive** | Dials more numbers than free agents and drops the extras. | **Not offered.** It creates "silent calls" (the person answers and nobody is there), which annoys people, harms trust and is restricted in many countries. |

**Progressive dialling, exactly:**
1. The dialer picks the next eligible target: not reached, tries left, gap passed, inside the window, all the checks in 5.2 passing.
2. It locks the target, so two dialers never take the same contact, and rings the agent's devices first (a short beep, and the details appear). Then it calls the number.
3. The result is written to the target and sent as a webhook. If the contact was not reached, the next try is scheduled after the gap.
4. When every target is reached or out of tries, the campaign is "Finished" and the `campaign.finished` webhook is sent.

**Automated calls without an agent** (a recorded reminder with "press 1 to confirm, 2 to speak to someone") use the same campaign machinery with an IVR instead of an agent. The keypress becomes the outcome and goes back to the connected system. This is a later phase (11).

## 5.5 Call-backs

A call-back request (from a queue's "press 1", from a missed or abandoned call, or from a company system through the API) becomes a task:

- Assigned to the queue; shown to free agents in it; the first to accept owns it.
- Due as soon as possible, or at a time the caller chose ("call me after 2 pm").
- Up to 3 tries, 15 minutes apart (configurable). The final result goes back as a webhook.

## 5.6 What the person called sees

- The organisation's number as caller ID. Never a hidden number: people ignore withheld calls, and some regulators consider it misleading.
- Later, a **branded caller name** where carriers support it.
- Numbers are registered with carriers, so they are not flagged as spam ("Likely scam") on people's phones.
