// A pretend GitHub for the sign-in tests. Whoever arrives is a new person, unless the test
// says they press Cancel with the cookie "cancel".
import { createServer } from "node:http";

let people = 0;
createServer((req, res) => {
  const url = new URL(req.url, "http://localhost");
  const json = (v) => res.setHeader("Content-Type", "application/json").end(JSON.stringify(v));
  if (url.pathname === "/login/oauth/authorize") {
    const answer = req.headers.cookie?.includes("cancel=1") ? { error: "access_denied" } : { code: String(++people) };
    const to = new URL(process.env.CALLBACK);
    to.search = new URLSearchParams({ ...answer, state: url.searchParams.get("state") }).toString();
    return res.writeHead(302, { Location: to.href }).end();
  }
  if (url.pathname === "/login/oauth/access_token") {
    let body = "";
    return req.on("data", (d) => (body += d)).on("end", () => json({ access_token: new URLSearchParams(body).get("code") }));
  }
  if (url.pathname === "/user") {
    const id = Number(req.headers.authorization.replace("Bearer ", ""));
    return json({ id, login: `person-${id}` });
  }
  res.end("ok");
}).listen(Number(process.env.PORT), "127.0.0.1");
