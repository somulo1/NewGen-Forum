// Sample mode data: customers, colleagues, queues and history the widget shows until the call centre service is connected.
const now = () => Date.now();
const MIN = 60000, HOUR = 3600000, DAY = 86400000;

export const CUSTOMERS = [
  { id: 'c1', name: 'Grace Wanjiku', phone: '+254712345678', account: 'LN-20431', product: 'Personal loan', balance: 48250, status: 'Current', kyc: 'Verified', tags: ['VIP'], lastContact: now() - 2 * DAY },
  { id: 'c2', name: 'Peter Otieno', phone: '+254722987654', account: 'LN-18822', product: 'Business loan', balance: 312000, status: 'In arrears (12 days)', kyc: 'Verified', tags: ['Collections'], lastContact: now() - 5 * HOUR },
  { id: 'c3', name: 'Mercy Achieng', phone: '+254733112233', account: 'WL-55210', product: 'Wallet', balance: 1520, status: 'Active', kyc: 'Pending documents', tags: ['KYC'], lastContact: now() - 9 * DAY },
  { id: 'c4', name: 'John Kamau', phone: '+254701445566', account: 'LN-30017', product: 'Asset finance', balance: 905400, status: 'Current', kyc: 'Verified', tags: [], lastContact: now() - 30 * DAY },
  { id: 'c5', name: 'Faith Njeri', phone: '+254745778899', account: 'SV-77120', product: 'Savings', balance: 64000, status: 'Active', kyc: 'Verified', tags: ['New'], lastContact: now() - 1 * DAY },
  { id: 'c6', name: 'Brian Mutua', phone: '+254790223344', account: 'LN-41200', product: 'Personal loan', balance: 22100, status: 'In arrears (40 days)', kyc: 'Verified', tags: ['Collections', 'Promise to pay'], lastContact: now() - 3 * HOUR },
  { id: 'c7', name: 'Aisha Hassan', phone: '+254711556677', account: 'WL-60321', product: 'Wallet', balance: 300, status: 'Frozen', kyc: 'Flagged', tags: ['Fraud review'], lastContact: now() - 12 * DAY }
];

export const AGENTS = [
  { ext: '1001', name: 'You', me: true, status: 'Available', queues: ['Collections', 'Customer care'], calls: 0, talk: 0 },
  { ext: '1002', name: 'Kevin Ondede', status: 'On a call', queues: ['Collections'], calls: 14, talk: 52 * MIN, since: now() - 3 * MIN, with: '+254722987654' },
  { ext: '1003', name: 'Salmon Eze', status: 'Available', queues: ['Customer care', 'Onboarding'], calls: 9, talk: 31 * MIN },
  { ext: '1004', name: 'Daisy Moraa', status: 'Wrap-up', queues: ['Customer care'], calls: 11, talk: 40 * MIN, since: now() - 40000 },
  { ext: '1005', name: 'Tom Kiprono', status: 'Away', queues: ['Onboarding'], calls: 6, talk: 18 * MIN },
  { ext: '1006', name: 'Lucy Wairimu', status: 'Ringing', queues: ['Collections', 'Customer care'], calls: 12, talk: 45 * MIN, since: now() - 8000 },
  { ext: '1007', name: 'Ian Barasa', status: 'Logged out', queues: ['Fraud'], calls: 0, talk: 0 }
];

export const QUEUES = [
  { name: 'Customer care', number: '6001', waiting: 3, longest: 95, answered: 128, abandoned: 6, sla: 91, target: 20, avgWait: 18, avgTalk: 214 },
  { name: 'Collections', number: '6002', waiting: 1, longest: 40, answered: 74, abandoned: 9, sla: 84, target: 30, avgWait: 26, avgTalk: 296 },
  { name: 'Onboarding', number: '6003', waiting: 0, longest: 0, answered: 41, abandoned: 1, sla: 97, target: 20, avgWait: 9, avgTalk: 180 },
  { name: 'Fraud', number: '6004', waiting: 0, longest: 0, answered: 12, abandoned: 0, sla: 100, target: 10, avgWait: 4, avgTalk: 402 }
];

export const DISPOSITIONS = ['Resolved', 'Promise to pay', 'Payment made', 'Call back requested', 'Wrong number', 'No answer', 'Escalated', 'KYC follow-up', 'Fraud report', 'Complaint'];

// ---- call routing (PBX: these become the PBX's IVR, ring group, time condition and queue settings) ----
export function seedRouting() {
  return {
    ivr: { greeting: 'Welcome to our customer care. For loans press 1. For your wallet press 2. To report fraud press 3. To speak to someone press 0.', timeoutSec: 8, retries: 2,
      options: [{ key: '1', to: 'Collections' }, { key: '2', to: 'Customer care' }, { key: '3', to: 'Fraud' }, { key: '0', to: 'Customer care' }, { key: '9', to: 'Repeat menu' }] },
    groups: [{ name: 'Collections team', strategy: 'Longest idle first', members: ['1001', '1002', '1006'], ringSec: 20 }, { name: 'Care team', strategy: 'Ring all', members: ['1001', '1003', '1004'], ringSec: 25 }],
    hours: { mon: ['08:00', '18:00'], tue: ['08:00', '18:00'], wed: ['08:00', '18:00'], thu: ['08:00', '18:00'], fri: ['08:00', '18:00'], sat: ['09:00', '13:00'], sun: null },
    afterHours: 'Voicemail', holidays: [{ date: '2026-12-12', name: 'Jamhuri Day' }, { date: '2026-12-25', name: 'Christmas Day' }, { date: '2026-12-26', name: 'Boxing Day' }],
    callbacks: true, announcePosition: true, announceEverySec: 45, maxWaitSec: 300
  };
}
export function seedCampaigns() {
  return [
    { id: 'k1', name: 'Arrears follow-up (Nov)', queue: 'Collections', status: 'Paused', retries: 2, retryMin: 60, window: ['09:00', '17:00'], list: [{ customerId: 'c2', tries: 1, result: 'No answer' }, { customerId: 'c6', tries: 1, result: 'Promise to pay' }, { customerId: 'c4', tries: 0, result: '' }] },
    { id: 'k2', name: 'KYC reminders', queue: 'Onboarding', status: 'Draft', retries: 1, retryMin: 120, window: ['10:00', '16:00'], list: [{ customerId: 'c3', tries: 0, result: '' }, { customerId: 'c7', tries: 0, result: '' }] }
  ];
}
export function seedCallbacks() {
  return [{ id: 'cb1', number: '+254745778899', customerId: 'c5', queue: 'Customer care', askedAt: now() - 25 * MIN, status: 'Waiting' }];
}

export function seedHistory() {
  const rows = [
    ['in', 'c2', 'Answered', 4 * MIN + 12000, 'Promise to pay', 2 * HOUR, true],
    ['out', 'c6', 'Answered', 6 * MIN, 'Promise to pay', 3 * HOUR, true],
    ['in', null, 'Missed', 0, '', 4 * HOUR, false, '+254799000111'],
    ['out', 'c3', 'No answer', 0, 'No answer', 6 * HOUR, false],
    ['in', 'c5', 'Answered', 2 * MIN + 40000, 'Resolved', DAY, true],
    ['out', 'c1', 'Answered', 9 * MIN, 'Resolved', 2 * DAY, true],
    ['in', 'c7', 'Answered', 12 * MIN, 'Fraud report', 3 * DAY, true],
    ['in', null, 'Voicemail', 0, '', 3 * DAY + HOUR, false, '+254708123456']
  ];
  return rows.map(([dir, cid, result, dur, disp, ago, rec, raw], i) => ({ id: 'h' + i, dir, customerId: cid, number: raw || CUSTOMERS.find((c) => c.id === cid).phone, result, duration: dur, disposition: disp, at: now() - ago, recorded: rec, note: '', agent: 'You' }));
}

export function seedThreads() {
  return [
    { id: 't1', customerId: 'c6', channel: 'SMS', unread: 1, msgs: [{ from: 'me', text: 'Hello Brian, a reminder that KES 4,500 is due on Friday. Reply PAY to get the paybill details.', at: now() - DAY }, { from: 'them', text: 'PAY', at: now() - 20 * HOUR }, { from: 'me', text: 'Paybill 400200, account LN-41200. Thank you.', at: now() - 20 * HOUR + MIN }, { from: 'them', text: 'Will pay on Friday evening', at: now() - 2 * HOUR }] },
    { id: 't2', customerId: 'c3', channel: 'SMS', unread: 0, msgs: [{ from: 'me', text: 'Hi Mercy, please upload a clear photo of your ID to finish verification.', at: now() - 3 * DAY }, { from: 'them', text: 'Sent it now', at: now() - 2 * DAY }] },
    { id: 't3', customerId: 'c1', channel: 'SMS', unread: 0, msgs: [{ from: 'me', text: 'Your loan top-up of KES 20,000 has been approved.', at: now() - 2 * DAY }] }
  ];
}

export function seedVoicemail() {
  return [
    { id: 'v1', box: 'Customer care', number: '+254708123456', customerId: null, at: now() - 3 * DAY - HOUR, duration: 38000, heard: false, transcript: 'Hi, I was charged twice for my wallet top-up yesterday. Please call me back on this number.' },
    { id: 'v2', box: 'My voicemail', number: '+254722987654', customerId: 'c2', at: now() - 26 * HOUR, duration: 21000, heard: true, transcript: 'This is Peter, about the business loan. I will be in the office after 2 pm.' }
  ];
}

export const DEFAULT_SETTINGS = {
  extension: '1001', callerId: 'Main line (0709 000 000)', callerIds: ['Main line (0709 000 000)', 'Collections (0709 000 100)', 'Customer care (0709 000 200)'],
  forwardAlways: '', forwardBusy: '', forwardNoAnswer: '', noAnswerSec: 25, dnd: false, autoAnswer: false,
  ringDevice: 'Browser', mic: '', speaker: '', alertWaitSec: 60, alertSla: 85, wrapUpSec: 30, tune: 'Calm care', tuneGreeting: true, maskNumbers: true, greeting: 'Default greeting', blocked: ['+254799000111'],
  queues: { 'Collections': true, 'Customer care': true, 'Onboarding': false, 'Fraud': false }
};
