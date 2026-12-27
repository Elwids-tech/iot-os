const fs = require("node:fs/promises");

async function exists(file) {
  try {
    await fs.access(file);
    return true;
  } catch {
    return false;
  }
}

// Whole or not at all: a file cut short by a full disk or a stopped manager would be
// read back as the tenant's.
async function replaceFile(file, text, uid) {
  const temporary = file + ".tmp";
  await fs.writeFile(temporary, text, { mode: 0o600 });
  if (uid !== undefined) await fs.chown(temporary, uid, uid).catch(() => {});
  await fs.rename(temporary, file);
}

module.exports = { exists, replaceFile };
