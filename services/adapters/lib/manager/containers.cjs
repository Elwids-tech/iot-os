// The tenants' containers, through the Docker command line.
const crypto = require("node:crypto");
const { spawn } = require("node:child_process");
const { ensure, project } = require("./settings.cjs");

function run(command, args, extraEnv = {}) {
  return new Promise((resolve, reject) => {
    const child = spawn(command, args, {
      env: { ...process.env, ...extraEnv },
      stdio: ["ignore", "pipe", "pipe"],
    });
    let out = "";
    child.stdout.on("data", (d) => {
      if (out.length < 200000) out += d;
    });
    child.stderr.resume();
    child.once("error", () => reject(Error("Runtime command unavailable")));
    child.once("exit", (code) =>
      code === 0 ? resolve(out) : reject(Error("Runtime command failed")),
    );
    const timer = setTimeout(() => {
      child.kill("SIGKILL");
      reject(Error("Runtime command timed out"));
    }, 60000);
    child.once("exit", () => clearTimeout(timer));
  });
}

async function docker(args, env) {
  return run("docker", args, env);
}

// As the compose services rotate theirs: one tenant's logs cannot fill the shared disk.
const LOG_OPTIONS = ["--log-driver", "json-file", "--log-opt", "max-size=10m", "--log-opt", "max-file=3"];

async function ensureContainer(name, options, env, revision = "") {
  const args = [...LOG_OPTIONS, ...options];
  let current;
  // Containers are recreated when their arguments or mounted configuration change.
  const spec = crypto
    .createHash("sha256")
    .update(JSON.stringify(args) + revision)
    .digest("hex")
    .slice(0, 16);
  try {
    current = JSON.parse(await docker(["inspect", name]))[0];
  } catch {}
  if (current) {
    ensure(
      current.Config.Labels?.["iot.adapter.project"] === project,
      "Runtime resource ownership mismatch",
    );
    const image = args[args.length - 1];
    const desired = (
      await docker(["image", "inspect", "--format", "{{.Id}}", image])
    ).trim();
    if (current.Image === desired && current.Config.Labels?.["iot.adapter.spec"] === spec) {
      await docker(["start", name]);
      return;
    }
    await docker(["stop", "--time", "20", name]);
    await docker(["rm", name]);
  }
  await docker(
    [
      "run",
      "-d",
      "--name",
      name,
      "--label",
      "iot.adapter.managed=true",
      "--label",
      "iot.adapter.project=" + project,
      "--label",
      "iot.adapter.spec=" + spec,
      "--restart",
      "unless-stopped",
      ...args,
    ],
    env,
  );
}

module.exports = { run, docker, ensureContainer };
