// adapter-manager: the only service with the Docker socket. It runs each tenant's broker
// and Node-RED runtime (ADR-010) and answers the API; lib/manager has its parts.
const { checkCertificates } = require("./lib/manager/certificates.cjs");
const { ensureContainer } = require("./lib/manager/containers.cjs");
const { server } = require("./lib/manager/server.cjs");
const { ensure, token } = require("./lib/manager/settings.cjs");
const { readRoutes } = require("./lib/manager/webhooks.cjs");

if (require.main === module) {
  ensure(
    token && token.length >= 32,
    "A manager bearer token of at least 32 characters is required",
  );
  server.listen(Number(process.env.PORT || 8090), "0.0.0.0");
  checkCertificates();
  setInterval(checkCertificates, 86400000).unref();
}

module.exports = { server, checkCertificates, ensureContainer, readRoutes };
