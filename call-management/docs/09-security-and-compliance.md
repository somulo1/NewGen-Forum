# 9. Security and compliance

We carry other companies' calls, their customers' voices and data from their systems. This chapter lists what the law and good practice require and how the service meets each point. **Legal requirements must be confirmed by legal and compliance teams (ours and each customer's). This is an engineering checklist, not legal advice.**

## 9.1 Roles: who is responsible for what

- **Each organisation** using the service is the **data controller** for its calls, recordings and contacts. It decides whether to record, what to keep, and for how long.
- **We** are the **data processor**. We act only on the organisation's settings, under a data processing agreement, and never use one organisation's data for another.
- **Carriers and cloud providers** we use are sub-processors, listed for customers and covered by agreements.

## 9.2 Laws and regulators to check against

| Source | Why it matters here |
|---|---|
| **Kenya Data Protection Act, 2019** and its regulations (ODPC) | Recordings, numbers and records are personal data; some is sensitive (financial, health). Requires a lawful basis, minimisation, retention limits, security, data subject rights, breach notification within 72 hours, registration, and a data protection impact assessment (DPIA) for high-risk processing such as recording and monitoring. |
| **Communications Authority of Kenya** | Licensing for carrying calls and using numbers; caller ID rules; unsolicited marketing rules. |
| **Sector rules, by profile** | Lenders: the Central Bank's rules for digital credit providers on fair debt collection. Health: confidentiality of patient information. Each profile (12 §12.7) lists the rules for its sector, and its defaults follow them (calling hours, contact limits, verification). |
| **Other countries' laws** (GDPR and similar) | Apply when an organisation serves people there. Data region, retention and rights tools are per-organisation settings for this reason. |

Actions for each organisation going live: a DPIA, a privacy notice covering recording and monitoring, registration with the regulator where required, and a signed data processing agreement with us.

## 9.3 Recording consent and transparency

- Recording is an organisation setting, per queue, number and extension. Where it is on:
  - **Inbound:** the greeting says the call may be recorded and why.
  - **Outbound:** the agent's script opens with it, or a short announcement plays when the call is answered (a setting).
- What happens when a caller objects is the organisation's policy: continue without recording where its rules allow, or offer another channel.

## 9.4 Permissions (enforced on the server)

| Permission | Lets a person |
|---|---|
| `calls.use` | Have an extension, use the softphone, see their own calls and the contacts they are on a call with |
| `calls.supervise` | See their teams' calls and the wallboard; listen, whisper, barge |
| `calls.recordings.play` / `.download` | Play / download recordings (download needs a reason) |
| `calls.campaigns.manage` / `.run` | Create / run campaigns |
| `calls.dnc.manage` | Edit the do-not-call list |
| `calls.routing.manage` | Change hours, menus, queues, groups and routes |
| `calls.admin` | Manage extensions, devices, numbers, caller IDs |
| `calls.integrations.manage` | Manage connectors, API keys and webhooks |
| `calls.contacts.restricted` | See connector fields marked restricted |
| `calls.reports` | See reports |
| `calls.audit` | See the compliance log |

Agents get `calls.use` only by default. Permissions are given through Hub's existing **Roles & permissions** page, under the Calls management widget. Each connector action also names the permission it needs (12 §12.3).

## 9.5 Encryption

| Data | In transit | At rest |
|---|---|---|
| Device ↔ engine audio | SRTP (DTLS-SRTP) only | — |
| Device ↔ engine signalling | SIP over WSS or TLS (TLS 1.2+, 1.3 preferred) only | — |
| Engine ↔ carrier | SIP over TLS + SRTP where the carrier supports it; otherwise a private link or VPN to the carrier, never plain SIP over the open internet | — |
| Hub ↔ callcenter, company systems ↔ public API | HTTPS / WSS (TLS 1.2+) | — |
| callcenter ↔ company systems (connectors) | HTTPS only; mutual TLS or signed requests where the system supports them | — |
| callcenter ↔ engine (ARI, control) | Private network + TLS | — |
| Recordings, voicemails | — | AES-256-GCM per file; keys per organisation in a KMS, rotated yearly |
| Connector and carrier secrets, push tokens | — | Encrypted with the organisation's key; decrypted only in memory when used |
| Databases and backups | — | Encrypted disks and encrypted backups |

Nothing the service or the app sends travels unencrypted, on any network, public or private.

## 9.6 Minimisation and masking

- Numbers are masked in the UI by default (`+254 ••• ••• 678`). "Show" reveals the number and is audited.
- Exports mask numbers unless the exporter has a specific permission.
- `callcenter` stores only a **snapshot** per call (reference, display name, source), never full records from company systems. Cached lookups expire (default 10 minutes) and hold no sensitive fields.
- Pushes to phones carry no record details (03 §3.6).
- Logs never contain recording content, connector responses or secrets. Numbers in logs are hashed.

## 9.7 Fraud and abuse controls

- **Toll fraud** (someone using the platform to make expensive calls): international and premium destinations off by default; per-organisation daily spend and minute caps; per-person and per-API-key call rate limits; alerts on unusual destinations, volumes or night-time spikes; automatic suspension when a cap is hit.
- **SIP attacks:** devices authenticate with short-lived per-device credentials (03 §3.5). Kamailio blocks scanners and floods (the pike module and ban lists), and accepts carrier traffic only from carrier addresses. Asterisk is never reachable from the internet.
- **Engine bypass:** a device cannot place an outbound call that `callcenter` did not approve (05 §5.3).
- **Account takeover through calls:** number changes are never done on a call (06 §6.4); failed verifications raise alerts.
- **Insider misuse:** agents see only the contacts they are calling or who call them; supervisors only their teams; every lookup, reveal, recording play and action is audited, with a monthly report of unusual activity per person.

## 9.8 Connector and API security

- **Outgoing calls to company systems:**
  - HTTPS only.
  - Addresses allowed per connector.
  - Private and internal address ranges blocked unless the organisation uses a private link, so a connector cannot be pointed at our own network.
  - Strict timeouts and response size limits.
- **Incoming calls to the public API:**
  - API keys stored only as hashes.
  - Scopes per key; optional IP allow-lists; rate limits per key.
  - Every request audited.
- **Webhooks:** signed with HMAC-SHA256 over a timestamp and the body, so the receiver can reject forged or replayed deliveries.
- Credentials for company systems are never shown again after they are saved, and can be rotated without downtime.

## 9.9 Audit log (tamper-evident)

Logged:
- device sign-ins and sign-outs
- every call placed, answered or transferred
- verifications and number reveals
- connector lookups and actions
- recording plays and downloads (with the reason)
- supervision sessions
- do-not-call, routing and directory changes
- campaign starts, exports and API key use
- refused actions

Each entry stores the hash of the previous one (`hash = SHA-256(prev_hash + entry)`, per organisation), so deleting or editing a row breaks the chain. A daily job verifies the chains and alerts on a break. The service's database user has no UPDATE or DELETE rights on the table.

## 9.10 Data subject requests

When a person asks what is held about them, or for a copy of their recordings, the organisation's data protection officer can export everything for one number or contact reference: calls, notes, outcomes and recordings. Deletion is supported where no legal retention obligation applies. The organisation decides that; the tool enforces it.

## 9.11 Retention (organisation settings, with defaults)

| Data | Default | Then |
|---|---|---|
| Call records, notes, outcomes | 7 years | Deleted or anonymised |
| Recordings and voicemails | 1 year | Deleted unless on legal hold |
| Raw engine events | 30 days | Deleted |
| Webhook delivery log | 7 days | Deleted |
| Contact lookup cache | 10 minutes (per connector) | Expires |
| Audit log | 7 years | Archived to cold storage |
