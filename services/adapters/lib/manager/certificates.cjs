// Each tenant's own CA and broker certificate (ADR-010).
const crypto = require("node:crypto");
const fs = require("node:fs/promises");
const path = require("node:path");
const { run } = require("./containers.cjs");
const { exists } = require("./files.cjs");
const { ensure, stateRoot, uuid } = require("./settings.cjs");

async function issueCertificates(dir, tenant, name, publicHost) {
  const tlsDir = path.join(dir, "tls");
  await fs.mkdir(tlsDir, { recursive: true, mode: 0o755 });
  ensure(/^[a-zA-Z0-9.-]+$/.test(publicHost), "Invalid public MQTT host");
  // Put in place last: while it is missing, the next request issues everything again.
  const certificate = path.join(tlsDir, "server.crt");
  if (await exists(certificate)) return;
  const signed = path.join(dir, "server.crt");
  const caKey = path.join(dir, "ca.key");
  const caCert = path.join(tlsDir, "ca.crt");
  await run("openssl", [
    "req",
    "-x509",
    "-newkey",
    "rsa:2048",
    "-nodes",
    "-keyout",
    caKey,
    "-out",
    caCert,
    "-days",
    "365",
    "-subj",
    "/CN=IoT tenant " + tenant.uuid,
  ]);
  await run("openssl", [
    "req",
    "-newkey",
    "rsa:2048",
    "-nodes",
    "-keyout",
    path.join(tlsDir, "server.key"),
    "-out",
    path.join(dir, "server.csr"),
    "-subj",
    "/CN=" + publicHost,
  ]);
  await fs.writeFile(
    path.join(dir, "server.ext"),
    `subjectAltName=${require("node:net").isIP(publicHost) ? "IP" : "DNS"}:${publicHost},DNS:${name}-mqtt\nextendedKeyUsage=serverAuth\n`,
  );
  await run("openssl", [
    "x509",
    "-req",
    "-in",
    path.join(dir, "server.csr"),
    "-CA",
    caCert,
    "-CAkey",
    caKey,
    "-CAcreateserial",
    "-out",
    signed,
    "-days",
    "365",
    "-extfile",
    path.join(dir, "server.ext"),
  ]);
  await fs.chmod(caKey, 0o600);
  await fs.chmod(path.join(tlsDir, "server.key"), 0o600);
  await fs.chown(path.join(tlsDir, "server.key"), 1883, 1883);
  await fs.rename(signed, certificate);
}

// A tenant's CA and broker certificate last a year and nothing renews them (ADR-010):
// say so while there is still time. Renewal is in docs/ops/incident-runbook.md.
const CERTIFICATE_WARNING_DAYS = 30;
let expiringCertificates = 0;

async function checkCertificates(now = Date.now()) {
  const found = [];
  for (const tenant of await fs.readdir(stateRoot).catch(() => [])) {
    if (!uuid.test(tenant)) continue;
    for (const [certificate, file] of [["CA", "ca.crt"], ["broker", "server.crt"]]) {
      let expires;
      try {
        expires = new Date(new crypto.X509Certificate(await fs.readFile(path.join(stateRoot, tenant, "tls", file))).validTo);
      } catch (error) {
        if (error.code !== "ENOENT") console.warn(`Tenant ${tenant}: the ${certificate} certificate could not be read`);
        continue;
      }
      if (expires - now > CERTIFICATE_WARNING_DAYS * 86400000) continue;
      console.warn(`Tenant ${tenant}: ${certificate} certificate ${expires < now ? "expired" : "expires"} ${expires.toISOString()}; renew it (incident runbook, tenant certificates)`);
      found.push({ tenant, certificate, expires_at: expires.toISOString() });
    }
  }
  expiringCertificates = found.length;
  return found;
}

module.exports = { issueCertificates, checkCertificates, expiring: () => expiringCertificates };
