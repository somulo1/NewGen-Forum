# 7. Call features in detail

For each feature: what the user sees, what actually happens underneath, and the rules.

## 7.1 Mute
- **User:** Mute button; the REC chip and timer keep running.
- **Underneath:** the device stops sending microphone audio. No SIP message; the engine still records the other party's side.
- **Rule:** muting does not pause recording.

## 7.2 Hold
- **User:** Hold → the other party hears the hold tune; the agent sees "On hold · caller hears Calm care" and can press **Hear tune**.
- **Underneath:** the device asks callcenter, which moves the other party into a holding bridge with the organisation's **hold music** (ARI). The service records hold start and stop.
- **Rules:** hold time is measured per call (reports: average hold time). After 60 s on hold the agent gets a reminder; after 3 minutes the supervisor sees it on the wallboard.

## 7.3 Keypad (DTMF)
- Sends RFC 4733 events through the engine. Used when calling another company's menu (a bank, a supplier's helpline).
- Digits sent are stored on the call **only if** the target is not a contact (people sometimes type PINs when confused; we never store digits sent on contact calls).

## 7.4 Transfer
| Type | What the agent does | What happens |
|---|---|---|
| **Blind** | Transfer now → enters 1004 / a queue / an external number | callcenter rings the target and moves the caller to it (ARI). The agent's leg ends. If the target does not answer, the call goes to the target's voicemail or back to the queue (a routing setting). |
| **Attended** | Talk first → target answers → agent briefs them → Complete transfer | callcenter creates a consult leg to the target while the caller is on hold; Complete joins the caller to the target. "Back to the caller" hangs up the consult leg and resumes. |

- Transfers to external numbers are allowed only to an allow-list (e.g. partner helplines), set by an admin.
- The contact card, verification state and notes **travel with the call**: the receiving agent sees "Transferred from Daisy (1004) · verified ✔ · note: wants to change plan".
- One call record spans the transfer; each agent's talk time is stored separately.

## 7.5 Add someone (conference)
- Up to 5 parties in total. The engine mixes the audio (an ARI mixing bridge).
- Use cases: a supervisor or a colleague from another team joins; an interpreter.
- The other party hears a short join tone. Everyone added is listed on the call and in the record.

## 7.6 Park
- Puts the call on a numbered parking slot (e.g. 701); anyone in the team can pick it up from the "Parked" chip or by dialling the slot.
- If nobody picks up within 2 minutes, it rings back the agent who parked it.

## 7.7 Recording (mandatory)
- **Every call is recorded from answer to hang-up and cannot be paused or stopped.** Whether an organisation records, and for which queues, numbers and extensions, is its setting; where it is on, it is "always" and Hub has no pause control.
- The caller hears the notice in the greeting ("this call may be recorded"); for outbound calls the agent states it in the opening line, which is in the call script.
- **Archive flow:** call ends → the engine node finishes the file → archiver picks it up from the node → computes SHA-256 → encrypts with the service's key (AES-256-GCM, keys in a KMS/vault) → uploads to object storage → deletes it from the node's disk after verifying the upload → stores metadata (call ID, duration, checksum, storage key, retention date).
- **Playback:** only with `calls.recordings.play`; streamed through the service (never a public link); every play and download is written to the audit log with who, when, why (a reason field is required for downloads).
- **Retention:** default 1 year (setting), then deleted automatically unless under legal hold (a dispute, complaint or court order). Retention is a compliance decision (09, 11).

## 7.8 Voicemail
- Boxes: one per agent extension and one per queue (Customer care, Collections, …).
- The engine records the message and callcenter gets the event; the archiver stores it like a recording.
- **Transcription:** optional speech-to-text (phase 3) so agents can read messages; transcripts are stored with the message.
- A queue voicemail is a **task**: assigned to the queue, someone must call back and mark it handled. Unhandled for 2 working hours → wallboard alert.

## 7.9 Agent status and queue membership
| Status | Queue sends calls? | Set by |
|---|---|---|
| Available | Yes | Agent |
| On a call / Ringing | No | Engine events |
| Wrap-up | No (for N seconds) | System after each call |
| Away, Lunch, Busy | No (queue pause with reason) | Agent |
| Do not disturb | No, and direct calls go to voicemail | Agent |
| Offline | No (no device signed in) | System |
| Logged out of queue X | Not for that queue | Agent switch on Monitoring, or supervisor |

Every status change is stored with time, so reports can show time spent in each status (occupancy, adherence).

## 7.10 Supervision (listen, whisper, barge)
| Mode | Supervisor hears | Agent hears supervisor | Customer hears supervisor |
|---|---|---|---|
| Listen | Both | No | No |
| Whisper | Both | Yes | No |
| Barge in | Both | Yes | Yes |

- Requires `calls.supervise`, and only for agents in the supervisor's teams/queues.
- Started from Monitoring; underneath, callcenter creates an ARI **snoop** channel on the agent's call (listen: hear both; whisper: speak to the agent only) or adds the supervisor to the bridge (barge), and rings the supervisor's devices.
- Every session is logged (who, which call, mode, start, end) in the compliance log.

## 7.11 Messaging (later phase)
SMS and WhatsApp come after calls (11). The design leaves room for them: one thread per contact next to their calls, sender IDs and templates per organisation, delivery reports, and opt-out words ("STOP") added to the organisation's do-not-contact list automatically. Until then, a connector action can send a message through the company's own messaging provider (12 §12.3).

## 7.12 Wallboard and alerts (Monitoring)
Live, pushed every second from Redis: per queue waiting callers, longest wait, answered/abandoned today, service level (% answered within the target, e.g. 20 s), average wait and talk; per agent status, time in status, calls today, talk time.

Alerts (thresholds in Settings): longest wait over X s; service level under Y%; agent in wrap-up/away longer than Z min; trunk channels over 80% used; an agent's line quality poor for 2 minutes. Alerts can be dismissed; they come back if the problem clears and recurs.

## 7.13 Reports
All from the `calls` table (and status history), never from the engine directly, so they cover transfers, outcomes and data from connected systems:

| Report | Key figures |
|---|---|
| Calls by day/hour | inbound, outbound, answered, abandoned, missed |
| Queue performance | service level, average speed of answer, abandon rate, longest wait |
| Agent performance | calls, talk time, average handle time (talk + hold + wrap-up), missed, outcomes |
| Outcomes | count per outcome, with the outcome's extra fields (e.g. promise-to-pay amount and kept rate, appointments booked, sales value) |
| Campaigns | reached %, tries per reach, outcomes |
| First contact resolution | % of callers who did not call again within 7 days on the same issue |

Exports to CSV and scheduled emailed reports (phase 3).
