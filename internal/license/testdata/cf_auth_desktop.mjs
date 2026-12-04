import { createServer } from "node:http";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { Readable } from "node:stream";

const checkout = process.argv[2];
const load = (path) => import(pathToFileURL(join(checkout, path)).href);
const { createAppHandler } = await load("src/app.mjs");
const { applyBootstrapIfNeeded } = await load("src/bootstrap.mjs");
const { signJwt } = await load("src/jwks.mjs");
const { createMemoryDb } = await load("src/memory-db.mjs");
const { createMemoryKv } = await load("src/memory-kv.mjs");
const { createApp } = await load("src/oauth.mjs");
const { bindUserToService } = await load("src/services.mjs");
const { createSessionToken } = await load("src/session.mjs");
const { createUser, getUserById } = await load("src/users.mjs");
const { calculateJwkThumbprint, exportJWK, exportPKCS8, exportSPKI, generateKeyPair } = await load("node_modules/jose/dist/webapi/index.js");

const issuer = "https://auth.example.test";
const clientId = "desktop-client";
const serviceId = "connect-hub-desktop";
const db = createMemoryDb();
const signer = await generateKeyPair("RS256", { modulusLength: 2048, extractable: true });
const privateKey = await exportPKCS8(signer.privateKey);
const env = {
  db, kv: createMemoryKv(), JWT_SECRET: "local-test-only-desktop-jwt-secret",
  PUBLIC_BASE_URL: issuer, DESKTOP_OAUTH_CLIENT_ID: clientId,
  DESKTOP_LICENSE_KID: await calculateJwkThumbprint(await exportJWK(signer.publicKey)),
  resolveSecret: async (name) => name === "DESKTOP_LICENSE_RSA_PRIVATE_KEY" ? privateKey : null
};
await createApp(db, {
  serviceId, clientId, name: "Desktop integration test", clientType: "public", tokenEndpointAuthMethod: "none",
  grantTypes: ["authorization_code"], allowedScopes: ["openid", "desktop.use"],
  redirectUris: ["http://127.0.0.1/desktop/oauth/callback"], nativeLoopbackRedirect: true
});
const user = await createUser(db, { email: "desktop-user@example.test" });
await bindUserToService(db, user.id, serviceId, "user", ["desktop.use"]);
const userToken = await createSessionToken(env, await getUserById(db, user.id), { amr: ["pwd"] });
const admin = await createUser(db, { email: "desktop-admin@example.test" });
await applyBootstrapIfNeeded(db, {}, admin.id);
const adminToken = await createSessionToken(env, await getUserById(db, admin.id), { amr: ["pwd"] });
const accessToken = await signJwt({
  iss: issuer, aud: clientId, sub: user.id, scope: "openid desktop.use", client_id: clientId, token_use: "user"
}, env);
const handler = createAppHandler(env);
const server = createServer(async (incoming, outgoing) => {
  const init = { method: incoming.method, headers: incoming.headers };
  if (incoming.method !== "GET") {
    init.body = Readable.toWeb(incoming);
    init.duplex = "half";
  }
  const response = await handler(new Request(issuer + incoming.url, init));
  outgoing.writeHead(response.status, Object.fromEntries(response.headers));
  outgoing.end(Buffer.from(await response.arrayBuffer()));
});
server.listen(0, "127.0.0.1", async () => {
  console.log(JSON.stringify({
    address: `http://127.0.0.1:${server.address().port}`, subject: user.id,
    accessToken, adminToken, userToken, publicKey: await exportSPKI(signer.publicKey)
  }));
});
