<!-- Call center: "Call in as a customer". Plays exactly what a caller hears (greeting, phone menu, queue position and the care
     tune) and then rings this agent's phone, so the whole journey can be checked before real customers hear it. A simulation. -->
<template>
<div class="hub-overlay pbx-sim-wrap" @click.self="hangUp">
  <div role="dialog" aria-modal="true" aria-label="Call in as a customer" class="pbx-sim">
    <div class="pbx-row between"><strong>Calling as a customer</strong><button type="button" class="pbx-x" aria-label="Hang up and close" @click="hangUp">×</button></div>
    <div class="pbx-sim-phone">
      <span class="pbx-sub">{{ who }}</span>
      <strong class="pbx-sim-num">0709 000 200</strong>
      <span class="pbx-sim-time">{{ stage === 'recording' ? 'Recording ' + recSecs + 's' : timer }}</span>
      <span class="pbx-sim-stage" role="status" aria-live="polite">{{ stageText }}</span>
      <div v-if="stage === 'menu'" class="pbx-sim-opts"><span v-for="o in options" :key="o.key"><strong>{{ o.key }}</strong> {{ o.to }}</span></div>
      <div class="pbx-keys small"><button v-for="k in keys" :key="k" type="button" :disabled="!['menu', 'queue', 'recording'].includes(stage)" @click="press(k)"><strong>{{ k }}</strong></button></div>
      <button v-if="stage === 'recording'" type="button" class="pbx-btn go" @click="press('#')">Finish my message</button>
      <button type="button" class="pbx-btn stop big" @click="hangUp">Hang up</button>
    </div>
    <ol v-if="journey && journey.steps.length" class="pbx-sim-path"><li v-for="(s, i) in journey.steps" :key="i">{{ s }}</li></ol>
    <label class="pbx-field">Call in as<select v-model="as" :disabled="!['idle', 'ended', 'answered'].includes(stage)"><option value="">A new caller (unknown number)</option><option v-for="c in pbx.customers" :key="c.id" :value="c.id">{{ c.name }} · {{ c.product }}</option></select></label>
    <button v-if="['idle', 'ended', 'answered'].includes(stage)" type="button" class="pbx-btn go" @click="start">{{ stage === 'idle' ? 'Call our customer care' : 'Call again' }}</button>
    <span class="pbx-sub">You hear what the customer hears and press their keys. Every step, message and call-back is kept in Call history, Voicemail and Routing. When you are put through, answer the ringing card to finish the test.</span>
  </div>
</div>
</template>

<script>
import { pbx, simulateIncoming, customerOf } from '~/logic/pbx/store.js';
import { startTune, stopTune, tuneLevel, speak, stopSpeech, playClip, keyTone, beep, startRingback, stopRingback, stopRing, GREETING } from '~/logic/pbx/sounds.js';
import { MAIN, KEYS, menuNamed, resolve, isOpen, boxFor, newJourney, step, path, finish, saveVoicemail, saveCallback, recordMessage } from '~/logic/pbx/journey.js';

const wait = (ms) => new Promise((r) => setTimeout(r, ms));
const QUEUE_DEMO_SEC = 6;   // the test waits a few seconds in the queue, not the real maximum wait

export default {
  name: 'PbxCustomerSim',
  props: { greeting: { type: [Object, Boolean], default: false } },
  emits: ['close'],
  data() { return { pbx, as: '', stage: 'idle', started: 0, now: Date.now(), key: '', run: 0, keys: KEYS, menu: MAIN, target: '', position: 0, t: 0, journey: null, rec: null, recSecs: 0 }; },
  computed: {
    options() { return (menuNamed(this.menu) || this.pbx.routing.ivr).options; },
    who() { const c = this.as && customerOf(this.as); return c ? 'Calling from ' + c.name + '’s phone' : 'Calling from an unknown number'; },
    timer() { if (!this.started) return '0:00'; const s = Math.floor((this.now - this.started) / 1000); return Math.floor(s / 60) + ':' + String(s % 60).padStart(2, '0'); },
    stageText() {
      return { idle: 'Ready to call', ringing: 'Ringing…', greeting: 'Listening to the greeting', menu: this.menu + ': choose an option on the keypad',
        queue: 'Waiting for ' + this.target + ' · you are number ' + this.position, agent: 'Being put through to ' + this.target + '…', beforeTone: 'Leave your message after the tone',
        recording: 'Speak now. Press # or Finish my message when done.', answered: 'An agent answered. Test finished.', ended: 'Call ended' }[this.stage];
    }
  },
  watch: {
    // the agent answered the ringing card: the journey goes with the call into its history row
    'pbx.call'(c) { if (c && this.stage === 'agent') { stopTune(); stopSpeech(); c.path = path(this.journey); this.journey.done = true; this.stage = 'answered'; } },
    // the agent declined or let it ring out: the caller is offered voicemail, recorded on the agent's own history row
    'pbx.incoming'(v) {
      if (v || this.stage !== 'agent' || this.pbx.call) return;
      this.link(); step(this.journey, 'Not answered'); this.voicemail(this.target, this.run);
    }
  },
  mounted() { this.t = setInterval(() => { this.now = Date.now(); }, 500); },
  beforeUnmount() { clearInterval(this.t); this.hangUp(true); },
  methods: {
    stopAll() { this.run++; stopTune(); stopSpeech(); stopRingback(); },
    alive(run) { return run === this.run; },
    async say(text, run) { if (this.alive(run)) await speak(text, { duck: true, voice: this.pbx.settings.voiceName }); },
    // link: the agent's phone already filed this call (declined, do not disturb); the journey completes that row
    link() { const h = this.pbx.history[0]; if (h && h.at >= this.journey.started) this.journey.row = h; },
    end(result, queue) { finish(this.journey, result, queue); this.stopAll(); this.stage = 'ended'; },
    async start() {
      this.stopAll();
      const run = this.run; this.journey = newJourney(this.as); this.started = Date.now(); this.stage = 'ringing';
      startRingback(); await wait(2600); stopRingback(); if (!this.alive(run)) return;
      if (!isOpen()) return this.closed(run);
      this.stage = 'greeting';
      startTune(this.pbx.settings.tune, false);
      const g = this.greeting;
      if (g && g.url) await playClip(g.url); else if (g) await this.say(g.text || GREETING, run);
      if (this.alive(run)) this.menus(MAIN, run);
    },
    async closed(run) {
      const how = this.pbx.routing.afterHours;
      step(this.journey, 'Closed: ' + how);
      if (/Voicemail/.test(how)) return this.voicemail('Customer care', run);
      if (/Fraud/.test(how)) return this.queue(resolve('Fraud'), run);
      await this.say('Thank you for calling. We are closed right now. Please call again during our opening hours. Goodbye.', run);
      if (this.alive(run)) this.end('Closed: heard the after-hours message');
    },
    // ask plays a menu and waits for a valid key, as often as Routing says; '' when the caller never picks one
    async ask(m, run) {
      const tries = (m.retries ?? this.pbx.routing.ivr.retries) + 1, secs = m.timeoutSec || this.pbx.routing.ivr.timeoutSec;
      for (let i = 0; i < tries && this.alive(run); i++) {
        this.key = '';
        await this.say(m.greeting, run);
        for (let w = 0; w < secs * 10 && !this.key && this.alive(run); w++) await wait(100);
        if (m.options.some((o) => o.key === this.key)) return this.key;
        if (this.key) { step(this.journey, this.menu + ': pressed ' + this.key + ' (not an option)'); await this.say('Sorry, that is not one of the options.', run); }
      }
      return '';
    },
    async menus(name, run) {
      for (let hops = 0; hops < 20 && this.alive(run); hops++) {
        const m = menuNamed(name) || this.pbx.routing.ivr;
        this.menu = menuNamed(name) ? name : MAIN; this.stage = 'menu';
        if (!m.options.length) return this.queue(resolve('Customer care'), run);
        const k = await this.ask(m, run);
        if (!this.alive(run)) return;
        const opt = m.options.find((o) => o.key === k) || m.options.find((o) => o.key === '0');
        if (!opt) { step(this.journey, this.menu + ': no choice'); await this.say('We did not get a choice. Goodbye.', run); return this.end('Hung up: no choice in ' + this.menu); }
        step(this.journey, this.menu + ': ' + (k ? 'pressed ' + k : 'no key, sent on') + ' → ' + opt.to);
        const d = resolve(opt.to);
        if (d.type === 'repeat') continue;
        if (d.type === 'menu') { name = d.name; continue; }
        if (d.type === 'hangup') { await this.say('Thank you for calling. Goodbye.', run); return this.end('Ended by the menu'); }
        if (d.type === 'voicemail') return this.voicemail(d.name, run);
        return this.queue(d, run);
      }
    },
    // the queue (or a group or a person): place in line, the call-back offer, then this agent's phone rings
    async queue(d, run) {
      this.target = d.name; this.stage = 'queue'; this.key = '';
      this.position = d.type === 'queue' ? Math.max(1, ((this.pbx.queues.find((q) => q.name === d.name) || {}).waiting || 0) + 1) : 1;
      if (d.type !== 'queue') await this.say('Connecting you to ' + d.name.replace(/\s*\(\d+\)$/, '') + '.', run);
      else if (this.pbx.routing.announcePosition) await this.say('You are caller number ' + this.position + ' in the queue. Thank you for waiting.', run);
      if (d.type === 'queue' && this.pbx.routing.callbacks) await this.say('To keep your place and have us call you back, press 1 at any time.', run);
      for (let w = 0; w < QUEUE_DEMO_SEC * 10 && this.alive(run); w++) {
        if (this.key === '1' && d.type === 'queue' && this.pbx.routing.callbacks) {
          step(this.journey, d.name + ': asked for a call back');
          saveCallback(this.journey, d.name);
          await this.say('Thank you. We will call you back on this number shortly. Goodbye.', run);
          return this.end('Call back requested', d.name);
        }
        await wait(100);
        if (w % 20 === 19 && this.position > 1) this.position--;
      }
      if (!this.alive(run)) return;
      step(this.journey, 'Put through to ' + d.name);
      this.stage = 'agent'; tuneLevel(0.35);
      simulateIncoming(d.type === 'queue' ? d.name : 'Customer care', this.as || null);
      if (!this.pbx.incoming && this.stage === 'agent') { this.link(); step(this.journey, 'No agent took it'); this.voicemail(d.name, run); }
    },
    // voicemail: the caller hears the prompt and the tone, then speaks; the recording is kept in the Voicemail tab
    async voicemail(target, run) {
      stopTune(); this.stage = 'beforeTone';
      const box = boxFor(target);
      await this.say('Please leave your message after the tone. Press hash when you are done.', run);
      if (!this.alive(run)) return;
      beep(); await wait(600);
      this.rec = recordMessage(60, this.pbx.settings.mic); this.stage = 'recording'; this.recSecs = 0; this.key = '';
      const tick = setInterval(() => { this.recSecs++; }, 1000);
      try {
        const msg = await this.rec.done;
        saveVoicemail(this.journey, box, msg);
        step(this.journey, 'Left a ' + Math.round(msg.duration / 1000) + 's message in ' + box);
        if (this.alive(run)) await this.say('Thank you. Your message has been recorded. Goodbye.', run);
        this.end('Left a voicemail', target);
      } catch (e) {
        step(this.journey, 'Voicemail: the microphone was not allowed');
        this.end('Hung up at voicemail (no microphone)', target);
      } finally { clearInterval(tick); this.rec = null; }
    },
    press(k) {
      keyTone(k); this.key = k;
      if (this.stage === 'recording' && k === '#' && this.rec) this.rec.stop();
    },
    hangUp(silent) {
      if (this.rec) { this.rec.stop(); this.stopAll(); return silent === true || this.$emit('close'); }   // a message is kept when the caller hangs up
      if (this.journey && !this.journey.done && this.stage !== 'idle') { step(this.journey, 'Caller hung up'); finish(this.journey, 'Caller hung up (' + this.stageText.split(' ·')[0].toLowerCase() + ')', this.target); }
      this.stopAll();
      if (this.stage === 'agent' && this.pbx.incoming) { stopRing(); this.pbx.incoming = null; }
      if (silent !== true) this.$emit('close');
    }
  }
};
</script>

<style>
.pbx-sim-wrap { position: fixed; inset: 0; z-index: 85; background: rgba(5,10,8,0.6); display: flex; align-items: center; justify-content: center; padding: 16px; }
.pbx-sim { width: 380px; max-width: 100%; max-height: 100%; overflow-y: auto; box-sizing: border-box; padding: 18px; border-radius: 20px; background: var(--k-16201C,#16201C); border: 1px solid var(--k-2A3832,#2A3832); display: flex; flex-direction: column; gap: 12px; color: var(--k-E8EFEA,#E8EFEA); }
.pbx-sim-phone { display: flex; flex-direction: column; align-items: center; gap: 8px; padding: 16px; border-radius: 18px; background: var(--k-121B17,#121B17); text-align: center; }
.pbx-sim-num { font-family: 'Space Grotesk', sans-serif; font-size: 22px; }
.pbx-sim-time { font-variant-numeric: tabular-nums; color: var(--k-9DB0A6,#9DB0A6); }
.pbx-sim-stage { min-height: 20px; font-size: 13px; color: var(--k-B8F36B,#B8F36B); font-weight: 600; }
.pbx-sim-opts { display: flex; flex-wrap: wrap; justify-content: center; gap: 6px; font-size: 12px; }
.pbx-sim-opts span { padding: 3px 8px; border-radius: 10px; background: var(--k-1D2A25,#1D2A25); }
.pbx-sim .pbx-keys { width: 100%; max-width: 260px; }
.pbx-sim .pbx-keys button:disabled { opacity: 0.45; cursor: default; }
.pbx-sim-path { margin: 0; padding-left: 18px; font-size: 12px; color: var(--k-9DB0A6,#9DB0A6); display: grid; gap: 2px; max-height: 120px; overflow-y: auto; }
</style>
