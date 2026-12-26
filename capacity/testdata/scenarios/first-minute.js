import http from 'k6/http';
import { answered, arrivals, arrive, completed, failed, handleSummary, options as shared, rate, sut } from '../lib/steps.js';

export { handleSummary };
export const options = { ...shared, scenarios: arrivals('first_minute', rate) };

export default function () {
  arrive();
  const responses = http.batch(['one', 'two'].map((service) => ['GET', `http://${service}:8474/version`, null, sut]));
  responses.forEach(answered);
  const lost = responses.find((response) => response.status !== 200);
  if (lost) {
    failed(String(lost.error_code));
  } else {
    completed();
  }
}
