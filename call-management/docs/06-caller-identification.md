# 6. Caller identification from the company's own systems

How a ringing number becomes "Grace Wanjiku · Gold customer · 2 open tickets", whichever systems the company uses, and what happens when nobody matches. How connectors are set up is in 12.

## 6.1 The principle

**A phone number identifies a phone, not a person.** Numbers get recycled by carriers, shared in families, lent, ported or spoofed. So the system does two separate things:

1. **Identify (suggest):** from the number, suggest who is probably calling. Fast and automatic.
2. **Verify (confirm):** before discussing anything sensitive, the agent confirms the caller's identity with questions. Only a verified call unlocks sensitive details. Whether verification is needed, and what is sensitive, is set per organisation and profile: a bank needs it, and a pizza delivery line does not.

## 6.2 The lookup, step by step

```
Number from the call: "0712 345 678" / "254712345678" / "+254712345678"
 │
 ▼ 1. Normalise to E.164 → +254712345678  (empty or anonymous → "Withheld"; garbage rejected)
 ▼ 2. Redis cache  key contacts:<org>:+254712345678  (TTL per connector, default 10 min; holds matches or "none")
 │       hit → done
 ▼ 3. The organisation's connectors, in the order the admin set, asked in parallel
 │       (each with its own timeout; the whole lookup waits at most 300 ms)
 │       e.g. CRM: GET /contacts?phone=…   loan system: GET /customers?phone=…   helpdesk: search by phone
 ▼ 4. Merge: the same person from two systems becomes one card with two sources
 ▼ 5. If nothing matched → Hub sources (6.4)
 ▼ 6. Build the caller card from the fields this agent may see → push to the ringing screen
 ▼ 7. Snapshot on the call row: contact reference(s), display name, source, match quality
```

The card is fetched in two stages: a small **match** (reference, name, tags, flags) for the ringing card, then the **summary** when the card opens. That keeps the ringing path fast and keeps large records out of the cache.

## 6.3 What a connector returns

Every connector, whatever the system behind it, is mapped to the same shape, so the screens never depend on one system:

| Field | Meaning | Example |
|---|---|---|
| `ref` | The record's ID in that system (used for links, actions and write-back) | `LN-20431`, `CRM-00912`, `PAT-7781` |
| `name` | Display name | Grace Wanjiku |
| `kind` | Customer, patient, supplier, staff, lead, … | customer |
| `phone_type` | How this number relates to them | primary, alternate, next of kin, employer |
| `tags` | Short labels shown on the card | VIP, In arrears (12 days), Pending documents |
| `flags` | Machine flags the service acts on | `do_not_contact`, `watch`, `vulnerable`, `priority` |
| `summary` | Field list for the open card, in the connector's order (label, value, sensitivity) | Balance KES 48,250 (sensitive), Next appointment 4 Dec |
| `links` | Deep links into the company system | "Open in CRM" |
| `verification` | Questions available for identity checks (never shown in full) | date of birth, last 3 digits of ID |

`sensitivity` is `normal`, `sensitive` (shown only after verification) or `restricted` (shown only with an extra permission). The organisation's admin decides each field's level when mapping the connector.

## 6.4 Nobody matched: identifying everyone else

A caller missing from the company's systems is not necessarily a stranger. `callcenter` then checks, in order:

| # | Source | What it finds | Card shows |
|---|---|---|---|
| 1 | **Hub people directory** | A colleague calling from their own mobile | "Staff: Kevin Ondede (Support)" |
| 2 | **Our own call history** | The number called or was called before, with a name an agent saved | "Called before (3 times) · saved as 'Mary – enquiry'" |
| 3 | **Captured callers register** | Numbers agents saved details for, not yet in any company system | "Lead: Mary Atieno, asked about prices" |
| — | Nothing | — | "Unknown caller · first call from this number" |

### Capturing an unknown caller
During or after the call, the agent fills a short form: name, reason for calling, and optionally the record they turned out to be (found by searching the connected system after verification).

- If the connector supports it, the agent can **create the record in the company system** from the form (a lead in the CRM, a ticket in the helpdesk). That is an action (12 §12.3).
- If an existing contact is calling from a **new number**, the agent cannot change their number directly. Number changes are a classic fraud route (SIM swap, account takeover), so the agent files a "number change request" through the connector, or as a task for the back office, and the company's own process applies.
- Otherwise the number goes into the captured callers register, so the next call shows the captured name.

### Avoiding confusion
- The card always says **where the name came from** ("from CRM", "saved by an agent on 3 Nov", "staff directory"). A name typed by an agent is never shown as if it came from a company system.
- Names from history or the register are shown in grey, marked "unverified".
- If a company system and our register disagree about a number, the company system wins and the register entry is flagged for review.

## 6.5 One number, several contacts

When a number matches more than one record (a shared family phone, a guarantor, a company switchboard, a recycled number), the card shows:

> **This number is used by 2 contacts.** Grace Wanjiku (primary number) · Peter Wanjiku (next of kin). Verify who is calling.

No sensitive details show until the agent picks one and, where required, verification passes. Primary numbers come first, then alternate numbers, then next of kin and employer.

## 6.6 Verification before sensitive details

When the profile requires it, the agent asks a set number of questions (default 2), chosen at random from those the connector provides. The agent ticks pass or fail for each. The answers are compared on screen (for example, only the last 3 digits of an ID are shown) and never stored.

- Pass → sensitive fields unlock. The call row stores `verified = true`, which questions were used, and by whom.
- Fail → sensitive fields stay hidden. Three failed verifications on one record within 24 hours raise an alert.
- Inbound calls still need verification even from the contact's primary number, because spoofing is cheap. Outbound calls to a registered number may need fewer questions (a setting), because we dialled it ourselves.
- An IVR step can verify before the agent answers (an account number plus a PIN checked by the connector). The agent then sees "Verified by menu".

## 6.7 Who sees what

Fields are shown by their sensitivity and by the viewer's permissions:

| Field sensitivity | Agent before verification | Agent after verification | Supervisor | People with `calls.contacts.restricted` |
|---|---|---|---|---|
| normal | ✔ | ✔ | ✔ | ✔ |
| sensitive | — | ✔ | ✔ | ✔ |
| restricted | — | — | — | ✔ |
| flags (watch, vulnerable) | tag only | tag only | ✔ | ✔ |

## 6.8 Speed and load

- One phone lookup per connector should answer in under 200 ms at the 95th percentile. The connected system needs an index on normalised phone numbers. Our test tool lists numbers in their data that cannot be parsed, so they can clean them up.
- The cache absorbs repeat callers and campaign calls. Each connector's cache time is a setting: short where the data changes often (a balance after a mobile payment), longer where it does not.
- A connector that keeps failing is switched off automatically for a minute (a circuit breaker), and the card shows "Details unavailable". Calls are never held up by a company system.
