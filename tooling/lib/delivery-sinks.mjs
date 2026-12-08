// Where the disposable Devices harness's mail and browser pushes land: a plain SMTP
// server and a push service on loopback, each writing what it takes to a directory
// for the verification scripts to read. Nothing leaves the machine.
import { createServer as createTcpServer } from "node:net"
import { createServer as createHttpServer } from "node:http"
import { mkdirSync, writeFileSync } from "node:fs"
import { createECDH, createHmac, createDecipheriv, randomBytes } from "node:crypto"
import { join } from "node:path"

export function mailDirectory(directory) {
  return join(directory, "mail")
}
export function pushDirectory(directory) {
  return join(directory, "push")
}

// startDeliverySinks listens on ports.mail (SMTP, no TLS or sign-in) and ports.push
// (HTTP), and answers the way a mail server and a push service do.
export async function startDeliverySinks(directory, ports) {
  const mail = mailDirectory(directory)
  const push = pushDirectory(directory)
  mkdirSync(mail, { recursive: true, mode: 0o700 })
  mkdirSync(push, { recursive: true, mode: 0o700 })
  let messages = 0
  let pushes = 0
  const sockets = new Set()
  const smtp = createTcpServer((socket) => {
    sockets.add(socket)
    socket.on("close", () => sockets.delete(socket))
    let buffer = ""
    let envelope = { from: "", to: [] }
    let data = null
    socket.write("220 sink.example.test ESMTP\r\n")
    socket.on("data", (bytes) => {
      buffer += bytes.toString("latin1")
      for (;;) {
        if (data !== null) {
          // The message ends at a line holding only a dot; a leading dot is doubled.
          const end = buffer.indexOf("\r\n.\r\n")
          if (end === -1) return
          const body = buffer.slice(0, end)
          buffer = buffer.slice(end + 5)
          messages += 1
          writeFileSync(
            join(mail, `${String(messages).padStart(4, "0")}.json`),
            JSON.stringify({ ...envelope, message: body.replace(/^\.\./gm, ".") }),
            { mode: 0o600 },
          )
          data = null
          envelope = { from: "", to: [] }
          socket.write("250 2.0.0 queued\r\n")
          continue
        }
        const end = buffer.indexOf("\r\n")
        if (end === -1) return
        const line = buffer.slice(0, end)
        buffer = buffer.slice(end + 2)
        const verb = line.slice(0, 4).toUpperCase()
        if (verb === "EHLO") socket.write("250-sink.example.test\r\n250 8BITMIME\r\n")
        else if (verb === "HELO") socket.write("250 sink.example.test\r\n")
        else if (verb === "MAIL") {
          envelope.from = line.replace(/^MAIL FROM:\s*/i, "")
          socket.write("250 2.1.0 OK\r\n")
        } else if (verb === "RCPT") {
          envelope.to.push(line.replace(/^RCPT TO:\s*/i, ""))
          socket.write("250 2.1.5 OK\r\n")
        } else if (verb === "DATA") {
          data = ""
          socket.write("354 End data with <CR><LF>.<CR><LF>\r\n")
        } else if (verb === "QUIT") {
          socket.end("221 2.0.0 Bye\r\n")
          return
        } else socket.write("250 OK\r\n")
      }
    })
    socket.on("error", () => {})
  })
  const service = createHttpServer((request, response) => {
    const chunks = []
    request.on("data", (chunk) => chunks.push(chunk))
    request.on("end", () => {
      pushes += 1
      writeFileSync(
        join(push, `${String(pushes).padStart(4, "0")}.json`),
        JSON.stringify({
          method: request.method,
          path: request.url,
          headers: request.headers,
          body: Buffer.concat(chunks).toString("base64"),
        }),
        { mode: 0o600 },
      )
      response.writeHead(201, { Location: `/messages/${pushes}` })
      response.end()
    })
  })
  await Promise.all([
    new Promise((resolve) => smtp.listen(ports.mail, "127.0.0.1", resolve)),
    new Promise((resolve) => service.listen(ports.push, "127.0.0.1", resolve)),
  ])
  return () => {
    smtp.close()
    service.close()
    for (const socket of sockets) socket.destroy()
    service.closeAllConnections()
  }
}

const base64url = (bytes) => Buffer.from(bytes).toString("base64url")

// vapidKeys is a key pair a deployment signs pushes with, as WEBPUSH_VAPID_* hold it.
export function vapidKeys() {
  const ecdh = createECDH("prime256v1")
  ecdh.generateKeys()
  return { publicKey: base64url(ecdh.getPublicKey()), privateKey: base64url(ecdh.getPrivateKey()) }
}

// browserKeys is what a browser gives a site that subscribes it: its public key and
// auth secret, and the private half it keeps to read what arrives.
export function browserKeys() {
  const ecdh = createECDH("prime256v1")
  ecdh.generateKeys()
  const auth = randomBytes(16)
  return { ecdh, p256dh: base64url(ecdh.getPublicKey()), auth: base64url(auth), secret: auth }
}

// readPush decrypts an aes128gcm push (RFC 8188, RFC 8291) as the browser would.
export function readPush(body, keys) {
  const salt = body.subarray(0, 16)
  const idLength = body[20]
  const serverKey = body.subarray(21, 21 + idLength)
  const content = body.subarray(21 + idLength)
  const hmac = (key, data) => createHmac("sha256", key).update(data).digest()
  const shared = keys.ecdh.computeSecret(serverKey)
  const info = Buffer.concat([Buffer.from("WebPush: info\0"), keys.ecdh.getPublicKey(), serverKey, Buffer.from([1])])
  const ikm = hmac(hmac(keys.secret, shared), info)
  const prk = hmac(salt, ikm)
  const cek = hmac(prk, Buffer.concat([Buffer.from("Content-Encoding: aes128gcm\0"), Buffer.from([1])])).subarray(0, 16)
  const nonce = hmac(prk, Buffer.concat([Buffer.from("Content-Encoding: nonce\0"), Buffer.from([1])])).subarray(0, 12)
  const decipher = createDecipheriv("aes-128-gcm", cek, nonce)
  decipher.setAuthTag(content.subarray(content.length - 16))
  const padded = Buffer.concat([decipher.update(content.subarray(0, content.length - 16)), decipher.final()])
  let end = padded.length - 1
  while (end >= 0 && padded[end] === 0) end -= 1
  if (padded[end] !== 2) throw new Error("A push record without its delimiter")
  return padded.subarray(0, end).toString("utf8")
}
