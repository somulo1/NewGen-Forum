// This browser as a phone: it signs in to the person's extension over secure WebSocket with short-lived credentials
// and carries the call audio. Calls go out only after the service approved them (the approval travels as X-Hub-Call).
const SLOT = 'hub.pbx.device:';
const AUDIO = { audio: true, video: false };

function remember(slot, id) { try { id ? localStorage.setItem(slot, id) : localStorage.removeItem(slot); } catch (e) { /* private window */ } }
function recall(slot) { try { return localStorage.getItem(slot); } catch (e) { return null; } }

// credentials renews this browser's device, or signs a new one in when it was signed out (410) or never existed.
async function credentials(api, slot) {
  const id = recall(slot);
  if (id) {
    try { return await api.call('POST', '/me/devices/' + encodeURIComponent(id) + '/credentials'); } catch (e) {
      if (e.status !== 410 && e.status !== 404) throw e;
      remember(slot, null);
    }
  }
  const c = await api.call('POST', '/me/devices', { kind: 'web', label: 'Web browser' });
  remember(slot, c.device_id);
  return c;
}

// With a relay (TURN) configured, media only ever goes through it, so the browser's private and LAN addresses are never offered.
function rtc(cred) {
  const ice = (cred.ice || []).filter((s) => s.urls && s.urls.length);
  return { iceServers: ice, iceTransportPolicy: ice.length ? 'relay' : 'all', bundlePolicy: 'max-bundle', rtcpMuxPolicy: 'require' };
}

export async function startPhone(api, account, on) {
  const mod = await import('jssip');
  const JsSIP = mod.default || mod;
  JsSIP.debug.disable('JsSIP:*');
  const slot = SLOT + account;
  let cred = await credentials(api, slot);
  const domain = cred.uri.split('@')[1];
  const audio = new Audio();
  audio.autoplay = true;
  let session = null, renewT = 0, stopped = false;

  const ua = new JsSIP.UA({
    sockets: [new JsSIP.WebSocketInterface(cred.wss)], uri: cred.uri, display_name: cred.display_name,
    authorization_user: cred.sip.username, password: cred.sip.password, register: true, register_expires: 300,
    session_timers: false, user_agent: 'Hub', no_answer_timeout: 120
  });

  const hear = (pc) => pc.addEventListener('track', (e) => { if (e.streams[0]) audio.srcObject = e.streams[0]; });
  const ended = (s, cause) => { if (session === s) session = null; audio.srcObject = null; on.ended(s.hubCall, cause); };

  ua.on('newRTCSession', ({ session: s, originator, request }) => {
    if (s.connection) hear(s.connection); else s.on('peerconnection', (e) => hear(e.peerconnection));
    s.on('ended', (e) => ended(s, e.cause));
    s.on('failed', (e) => ended(s, e.cause));
    s.on('confirmed', () => on.connected(s.hubCall));
    if (originator !== 'remote') return;
    s.hubCall = request.getHeader('X-Hub-Call') || '';
    if (session) { s.terminate({ status_code: 486 }); return; }
    session = s;
    on.incoming({ call: s.hubCall, number: s.remote_identity.uri.user, name: s.remote_identity.display_name || '' });
  });
  ua.on('registered', () => on.state('online'));
  ua.on('unregistered', () => on.state('offline'));
  ua.on('registrationFailed', (e) => on.state('failed', e.cause));

  // Credentials last a short while: fetch fresh ones a minute early; the next REGISTER uses them.
  const renew = () => {
    clearTimeout(renewT);
    renewT = setTimeout(async () => {
      if (stopped) return;
      try {
        cred = await credentials(api, slot);
        ua.set('authorization_user', cred.sip.username);
        ua.set('password', cred.sip.password);
      } catch (e) { on.state('failed', e.message); }
      renew();
    }, Math.max(30000, Date.parse(cred.sip.expires_at) - Date.now() - 60000));
  };
  ua.start();
  renew();

  return {
    // dial asks the service to approve the call, then places it with the approval attached.
    async dial(to) {
      if (session) throw new Error('Finish the current call first.');
      const ok = await api.call('POST', '/calls', { to });
      const s = ua.call('sip:' + ok.dial + '@' + domain, { extraHeaders: ['X-Hub-Call: ' + ok.call_id], mediaConstraints: AUDIO, pcConfig: rtc(cred) });
      s.hubCall = ok.call_id;
      session = s;
      return ok;
    },
    answer() { if (session && session.direction === 'incoming') session.answer({ mediaConstraints: AUDIO, pcConfig: rtc(cred) }); },
    decline() { if (session && !session.isEstablished()) session.terminate({ status_code: 486 }); },
    hangup() { if (session) session.terminate(); },
    mute(on) { if (session) on ? session.mute({ audio: true }) : session.unmute({ audio: true }); },
    dtmf(k) { if (session && session.isEstablished()) session.sendDTMF(k, { transportType: 'RFC2833' }); },
    busy: () => !!session,
    stop() {
      stopped = true;
      clearTimeout(renewT);
      if (session) session.terminate();
      ua.stop();
      audio.srcObject = null;
    }
  };
}
