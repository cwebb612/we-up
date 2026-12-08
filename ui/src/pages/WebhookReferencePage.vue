<script setup lang="ts">
import { RouterLink } from 'vue-router'
import { apiDocsUrl } from '../api'

const example = JSON.stringify(
  {
    event: 'monitor.up',
    time: '2026-12-07T16:03:00Z',
    monitor: { id: 3, name: 'NAS', type: 'http', target: 'https://nas.lan' },
    status: 'up',
    message: '200 OK',
    latency_ms: 12,
    cert_expires_at: '2027-02-14T00:00:00Z',
    days_left: 68,
    down_since: '2026-12-07T16:00:00Z',
    down_duration_s: 180,
  },
  null,
  2,
)
</script>

<template>
  <RouterLink to="/webhooks" class="back">← Webhooks</RouterLink>
  <h1>How webhooks work</h1>
  <section class="reference">
    <h2>When We Up sends a webhook</h2>
    <p class="muted">
      Each event goes to every active webhook as one <code>POST</code> with <code>Content-Type: application/json</code>.
    </p>
    <table>
      <thead>
        <tr><th>Event</th><th>Sent when</th></tr>
      </thead>
      <tbody>
        <tr>
          <td><code>monitor.down</code></td>
          <td>A monitor fails the number of checks in a row that its settings ask for. Only once for each outage.</td>
        </tr>
        <tr>
          <td><code>monitor.up</code></td>
          <td>A monitor that was down passes a check.</td>
        </tr>
        <tr>
          <td><code>cert.expiring</code></td>
          <td>The HTTPS certificate of a website monitor has fewer than 14, 7, or 1 days left. Once for each step.</td>
        </tr>
        <tr>
          <td><code>test</code></td>
          <td>You click <strong>Send test</strong> or add a webhook.</td>
        </tr>
      </tbody>
    </table>
    <p class="muted">
      If the URL does not answer with a 2xx status, We Up tries again after 5 seconds, 30 seconds, and 2 minutes.
    </p>

    <h2>What the body contains</h2>
    <pre><code>{{ example }}</code></pre>
    <table>
      <thead>
        <tr><th>Field</th><th>Value</th></tr>
      </thead>
      <tbody>
        <tr><td><code>event</code></td><td>One of the events above.</td></tr>
        <tr><td><code>time</code></td><td>When the event happened, in RFC 3339 UTC.</td></tr>
        <tr><td><code>monitor</code></td><td>The ID, name, type, and target of the monitor. <code>null</code> for <code>test</code>.</td></tr>
        <tr><td><code>status</code></td><td><code>up</code> or <code>down</code>. <code>null</code> for <code>test</code>.</td></tr>
        <tr><td><code>message</code></td><td>The result of the check, for example <code>200 OK</code> or <code>connection refused</code>.</td></tr>
        <tr><td><code>latency_ms</code></td><td>The response time of the check. <code>null</code> when nothing answered.</td></tr>
        <tr><td><code>cert_expires_at</code>, <code>days_left</code></td><td>The certificate expiry of an HTTPS monitor. Otherwise <code>null</code>.</td></tr>
        <tr><td><code>down_since</code></td><td>When the outage started. Only on <code>monitor.down</code> and <code>monitor.up</code>.</td></tr>
        <tr><td><code>down_duration_s</code></td><td>How long the outage lasted, in seconds. Only on <code>monitor.up</code>.</td></tr>
      </tbody>
    </table>
    <p class="muted">
      The <a :href="`${apiDocsUrl}#what-we-up-sends`" target="_blank" rel="noopener">API docs</a> also show how to
      check the signature.
    </p>
  </section>
</template>

<style scoped>
.reference {
  max-width: 820px;
}

.reference h2 {
  margin-top: 24px;
}

.reference h2:first-child {
  margin-top: 0;
}

.reference td:first-child {
  white-space: nowrap;
}

pre {
  margin: 0 0 16px;
  padding: 14px 16px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--bg-raised);
  overflow-x: auto;
}

pre code {
  word-break: normal;
}
</style>
