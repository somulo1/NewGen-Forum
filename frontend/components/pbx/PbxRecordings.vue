<!-- Call center > Recordings: the organisation's recorded calls, encrypted on the phone system; each play is audited there. -->
<template>
<section class="pbx-card">
  <p v-if="state === 'denied'" class="pbx-sub">Listening to recordings needs the recordings permission.</p>
  <p v-else-if="state === 'error'" class="pbx-err" role="alert">{{ err }}</p>
  <template v-else>
    <div class="pbx-table-wrap"><table class="pbx-table">
      <thead><tr><th>Call</th><th>Part</th><th>Length</th><th>Kept until</th><th></th></tr></thead>
      <tbody>
        <tr v-for="r in pageOf(list, page)" :key="r.id">
          <td class="nowrap">{{ fmtWhen(Date.parse(r.call_started)) }}<span v-if="callOf(r)" class="pbx-sub block">{{ callName(callOf(r).number) }} · {{ callOf(r).result }}</span></td>
          <td>{{ r.part }}</td><td>{{ fmtDur(r.duration_ms) }}</td><td class="nowrap">{{ new Date(r.expires_at).toLocaleDateString() }}</td>
          <td><button type="button" class="pbx-btn small ghost" @click="play(r)">Play</button></td>
        </tr>
        <tr v-if="!list.length"><td colspan="5" class="pbx-empty">{{ state === 'loading' ? 'Loading…' : 'No recordings yet. Turn on call recording for your organisation in the phone system settings.' }}</td></tr>
      </tbody>
    </table></div>
    <PbxPager :size="25" :total="list.length" :page="page" @update:page="page = $event" />
    <span v-if="err" role="alert" class="pbx-err">{{ err }}</span>
  </template>
</section>
</template>

<script>
import { useHubStore } from '~/composables/useHub';
import { pbx, fmtDur, fmtWhen } from '~/logic/pbx/store.js';
import { pbxApi } from '~/logic/pbx/live.js';
import { playBlob } from '~/logic/pbx/inbox.js';
import { pageOf, callName } from '~/logic/pbx/ui.js';

export default {
  name: 'PbxRecordings',
  data: () => ({ pbx, state: 'loading', err: '', list: [], page: 1 }),
  async mounted() {
    try { this.list = (await this.api().call('GET', '/recordings')).recordings || []; this.state = 'ready'; } catch (e) {
      this.state = e.status === 403 || e.status === 401 ? 'denied' : 'error'; this.err = e.message;
    }
  },
  methods: {
    fmtDur, fmtWhen, pageOf, callName,
    api() { return pbxApi(useHubStore().logic.srv); },
    callOf(r) { return this.pbx.history.find((h) => h.id === r.call_id); },
    play(r) { this.err = ''; playBlob(this.api(), '/recordings/' + encodeURIComponent(r.id) + '/audio').catch((e) => { this.err = e.message; }); }
  }
};
</script>
