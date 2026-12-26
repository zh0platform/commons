// One server-sent-event stream, held until the server ends it (xk6-sse in the generator's k6 build), with the latency
// of each event: its data is the server's send time in Unix milliseconds, read on the same machine's clock.
import sse from 'k6/x/sse';
// hold opens url with params (headers, tags) and returns its status and the events it received. Each event's latency
// goes to onLatency(ms, sentMs) with the server's send time.
export function hold(url, params, onLatency) {
  let events = 0;
  const response = sse.open(url, { method: 'GET', ...params }, (client) => {
    client.on('event', (event) => {
      events += 1;
      const sent = Number(event.data);
      onLatency(Date.now() - sent, sent);
    });
  });
  return { status: response ? response.status : 0, events };
}
