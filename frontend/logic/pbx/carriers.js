// Ready-made settings for common carriers. Choosing one only fills the form: every field stays editable, and "Other"
// works with any carrier that offers a SIP trunk.
export const CARRIERS = [
  { id: 'telnyx', name: 'Telnyx', host: 'sip.telnyx.com', transport: 'tls', port: 5061, register: true,
    note: 'Telnyx portal: create a SIP connection of type Credentials, attach an outbound voice profile, assign your number to it.' },
  { id: 'twilio', name: 'Twilio', host: '', hostHint: 'yourtrunk.pstn.twilio.com', transport: 'tls', port: 5061, register: false,
    ips: '54.172.60.0/30, 54.244.51.0/30, 54.171.127.192/30, 35.156.191.128/30, 54.65.63.192/30, 54.169.127.128/30, 54.252.254.64/30, 177.71.206.192/30',
    note: 'Twilio Elastic SIP Trunking (paid account): host is the trunk\'s Termination URI, user name and password a Credential List on it. Check Twilio\'s current signalling addresses.' },
  { id: 'africastalking', name: "Africa's Talking", host: '', hostHint: 'the SIP host in your Africa\'s Talking voice settings', transport: 'udp', port: 5060, register: true,
    note: "Use the SIP user name, password and host from your Africa's Talking voice account." },
  { id: 'safaricom', name: 'Safaricom', host: '', hostHint: 'the SIP host Safaricom gives you', transport: 'udp', port: 5060, register: false,
    note: 'Safaricom business SIP trunks usually work by address: enter the addresses they send calls from, and a user name only if they give one.' },
  { id: 'airtel', name: 'Airtel', host: '', hostHint: 'the SIP host Airtel gives you', transport: 'udp', port: 5060, register: false,
    note: 'Enter the host and the addresses Airtel sends calls from; add a user name and password if they give them.' },
  { id: 'pbx', name: 'Another phone system (Yeastar, 3CX, FreePBX…)', host: '', hostHint: 'pbx.company.com', transport: 'tls', port: 5061, register: true,
    note: 'On the other system, create a SIP trunk or register trunk with a user name and password, and use those here.' },
  { id: 'other', name: 'Other carrier', host: '', hostHint: 'sip.carrier.com', transport: 'tls', port: 5061, register: true,
    note: 'Any carrier with a SIP trunk: copy the host, port, transport and sign-in from their portal or welcome email.' }
];

export const blankTrunk = () => ({ carrier: 'other', name: '', host: '', transport: 'tls', port: 5061, register: true, username: '', password: '', ips: '' });

export function fromCarrier(id, current) {
  const c = CARRIERS.find((x) => x.id === id) || CARRIERS[CARRIERS.length - 1];
  return { ...current, carrier: c.id, name: c.id === 'other' ? current.name : c.name.split(' (')[0], host: c.host,
    transport: c.transport, port: c.port, register: c.register, ips: c.ips || '' };
}
