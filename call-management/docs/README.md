# Call management service: documentation

These documents describe the **call management service** (`callcenter`) before it is built: what it does, how a phone call moves through it, how each feature works, how it connects to a company's own systems, and how we build, secure, scale and run it.

There is no code here. The Hub frontend already has the Calls management screens. They currently run on simulated data in `frontend/logic/pbx/`, and every place that must reach the real system is marked `PBX:`. These documents describe the real backend behind those screens.

## The goal in one paragraph

Any organisation (a lender, a bank, a hospital, a utility, a retailer, a logistics firm, a government hotline) can run its inbound and outbound phone calls from inside Hub. Every person gets a **virtual extension** that rings on their phone app, their browser and, if they want one, a desk phone. Calls are routed through menus, queues and teams. Every call is matched to the right record in **the company's own systems** (CRM, loan system, helpdesk, patient records, ERP) the moment it rings, through connectors the company configures. Calls are recorded, measured and auditable. The company's systems can also **start calls and campaigns through our API** and receive the results back. We run our own call engine, so we do not depend on a third-party PBX such as Yeastar, and the service scales from a 5-person team to millions of calls a day.

**Scope now:** inbound and outbound voice calls. **Later:** SMS, WhatsApp and other channels. The design leaves room for them but does not build them yet.

## Start here

| Read | If you want to know |
|---|---|
| [01-voip-from-scratch.md](01-voip-from-scratch.md) | How a voice call travels over the internet: SIP, RTP, codecs, WebRTC, trunks, NAT. No prior knowledge assumed. |
| [02-architecture.md](02-architecture.md) | The pieces of the system, what each one does, and how they trust each other. |
| [03-call-engine-and-extensions.md](03-call-engine-and-extensions.md) | Our own call engine (Kamailio, rtpengine, Asterisk, controlled from Go), virtual extensions and devices, and moving customers off Yeastar. |
| [04-inbound-calls.md](04-inbound-calls.md) | Someone calls the company: every step from the carrier to the agent, with timings. |
| [05-outbound-calls.md](05-outbound-calls.md) | The company calls someone: click-to-call, call-backs, campaigns, caller ID and calling rules. |
| [06-caller-identification.md](06-caller-identification.md) | How a ringing number becomes a name and a record from the company's own systems, and what happens when nobody matches. |
| [07-call-features.md](07-call-features.md) | Each in-call and call-centre feature in detail: hold, transfer, conference, park, recording, voicemail, supervision, wallboard, reports. |
| [08-data-and-api.md](08-data-and-api.md) | The service's tables, the API Hub uses, and the live events it pushes. |
| [09-security-and-compliance.md](09-security-and-compliance.md) | Data protection, recording consent, permissions, audit, retention and fraud. |
| [10-operations.md](10-operations.md) | Deployment, scaling to millions of calls, monitoring, failure handling, disaster recovery. |
| [11-rollout-and-open-questions.md](11-rollout-and-open-questions.md) | The build plan in phases, and the decisions still to make. |
| [12-integrations.md](12-integrations.md) | Connecting any company's systems: connectors that fetch data, actions the agent can run, the public API, webhooks, and ready-made profiles per industry. |

`call-management-handbook.pdf` is the same material in one printable file, built from these documents by `handbook-source/build.py`.

## Words used in these documents

| Word | Meaning |
|---|---|
| **Organisation (tenant)** | One company using the service. Its data, numbers, extensions and settings are fully separated from every other organisation's. |
| **Call engine** | The software that actually carries calls: Kamailio (SIP edge), rtpengine (audio relay) and Asterisk (call handling). We run it; see 03. |
| **Extension** | An internal number (e.g. 1001) that belongs to **one person**, not to a device. |
| **Virtual extension** | An extension with no fixed phone. It rings every device the person has signed in on: phone app, browser, desk phone. |
| **Device** | One place an extension is signed in: a phone running the Hub app, a browser tab, or a desk phone. Each has its own credentials. |
| **Trunk** | The connection to a phone carrier (Safaricom, Airtel, a SIP provider). Calls to and from real phone numbers go over trunks. |
| **DID** | A public number people dial (e.g. 0709 000 200). The carrier delivers it on a trunk. |
| **SIP** | The signalling language phones and phone systems use to set up, change and end calls. |
| **RTP / SRTP** | The stream that carries the voice while a call is up. SRTP is the encrypted form; we use only SRTP. |
| **WebRTC** | The technology that lets a browser or the app be a phone, with encrypted audio. |
| **IVR** | The "press 1 for …" menu. |
| **Queue** | A line of waiting callers served by a group of agents. |
| **CDR** | Call detail record: the record of one call (who, when, how long, result). |
| **Contact** | The person or business on the other end of a call, as known to the company's own systems. |
| **Connected system** | A company system the service talks to through a connector: CRM, loan system, helpdesk, ERP, patient records. |
| **Connector** | A configured link to one connected system: how to look up contacts, what to show, which actions the agent may run. See 12. |
| **Profile** | A ready-made starting configuration for one kind of work (collections, customer care, sales, appointments, …). See 12. |
| **Call service** | The microservice described here (`callcenter`). |
