import http from 'k6/http';
import { check } from 'k6';
import { Rate, Trend } from 'k6/metrics';

const BASE_URL = __ENV.BASE_URL || 'http://localhost';
const PEAK_READ_RPS = Number(__ENV.PEAK_READ_RPS || 1000);
const PEAK_ORDER_RPS = Number(__ENV.PEAK_ORDER_RPS || 200);

const readErrors = new Rate('read_errors');
const orderErrors = new Rate('order_errors');
const orderLatency = new Trend('order_create_duration', true);

export const options = {
  scenarios: {
    catalog_read: {
      executor: 'ramping-arrival-rate',
      startRate: 100,
      timeUnit: '1s',
      preAllocatedVUs: 200,
      maxVUs: 1000,
      stages: [
        { duration: '20s', target: Math.floor(PEAK_READ_RPS / 2) },
        { duration: '40s', target: PEAK_READ_RPS },
        { duration: '20s', target: 0 },
      ],
      exec: 'catalogRead',
    },
    order_write: {
      executor: 'ramping-arrival-rate',
      startRate: 20,
      timeUnit: '1s',
      preAllocatedVUs: 50,
      maxVUs: 300,
      stages: [
        { duration: '20s', target: Math.floor(PEAK_ORDER_RPS / 2) },
        { duration: '40s', target: PEAK_ORDER_RPS },
        { duration: '20s', target: 0 },
      ],
      exec: 'createOrder',
    },
  },
  thresholds: {
    'http_req_duration{scenario:catalog_read}': ['p(95)<150', 'p(99)<400'],
    'http_req_duration{scenario:order_write}': ['p(95)<300', 'p(99)<800'],
    read_errors: ['rate<0.01'],
    order_errors: ['rate<0.02'],
  },
};

function jsonHeaders(token) {
  const headers = { 'Content-Type': 'application/json' };
  if (token) {
    headers['Authorization'] = `Bearer ${token}`;
  }
  return { headers };
}

function registerAndLogin(phone, password) {
  http.post(
    `${BASE_URL}/api/v1/auth/register`,
    JSON.stringify({ phone, password }),
    jsonHeaders(null)
  );
  const res = http.post(
    `${BASE_URL}/api/v1/auth/login`,
    JSON.stringify({ phone, password }),
    jsonHeaders(null)
  );
  check(res, { 'setup login 200': (r) => r.status === 200 });
  return res.json('access_token');
}

export function setup() {
  const suffix = Math.floor(1000000 + Math.random() * 8999999);
  const artistPhone = `+99890${suffix}`;
  const buyerPhone = `+99891${suffix}`;
  const password = 'LoadTestPassword123!';

  let artistToken = registerAndLogin(artistPhone, password);
  const artistRes = http.post(
    `${BASE_URL}/api/v1/artists/become`,
    JSON.stringify({ name: `Load Artist ${suffix}`, bio: 'k6 load test' }),
    jsonHeaders(artistToken)
  );
  check(artistRes, { 'setup become artist 201': (r) => r.status === 201 });
  const artistID = artistRes.json('id');

  artistToken = registerAndLogin(artistPhone, password);
  const albumRes = http.post(
    `${BASE_URL}/api/v1/albums`,
    JSON.stringify({
      artist_id: artistID,
      title: 'Load Test Album',
      description: 'k6 benchmark',
      cover_key: 'covers/k6.jpg',
      price: 500,
      currency: 'USD',
    }),
    jsonHeaders(artistToken)
  );
  check(albumRes, { 'setup create album 201': (r) => r.status === 201 });
  const albumID = albumRes.json('id');

  const buyerToken = registerAndLogin(buyerPhone, password);

  return { artistID, albumID, buyerToken };
}

export function catalogRead(data) {
  const albumRes = http.get(`${BASE_URL}/api/v1/albums/${data.albumID}`);
  const meRes = http.get(`${BASE_URL}/api/v1/users/me`, jsonHeaders(data.buyerToken));
  const artistRes = http.get(`${BASE_URL}/api/v1/artists/${data.artistID}`);

  const ok =
    check(albumRes, { 'album 200': (r) => r.status === 200 }) &&
    check(meRes, { 'me 200': (r) => r.status === 200 }) &&
    check(artistRes, { 'artist 200': (r) => r.status === 200 });

  readErrors.add(!ok);
}

export function createOrder(data) {
  const res = http.post(
    `${BASE_URL}/api/v1/orders`,
    JSON.stringify({
      items: [{ item_type: 'album', item_id: data.albumID }],
    }),
    jsonHeaders(data.buyerToken)
  );

  orderLatency.add(res.timings.duration);
  const ok = check(res, { 'order 201': (r) => r.status === 201 });
  orderErrors.add(!ok);
}
