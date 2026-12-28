// Cloudflare Email Routing worker for agents_im agent mailboxes.
//
// It forwards the untouched RFC 822 bytes to the mailbox service. Parsing,
// mailbox ownership and storage live in service/mailbox; this worker is only
// the Cloudflare inbound adapter. Requests are signed as:
//
//   HMAC-SHA256(secret, "<unix-seconds>." + rawMimeBytes)

function hex(buffer) {
  return [...new Uint8Array(buffer)]
    .map((byte) => byte.toString(16).padStart(2, "0"))
    .join("");
}

async function sign(secret, timestamp, raw) {
  const encoder = new TextEncoder();
  const prefix = encoder.encode(`${timestamp}.`);
  const signed = new Uint8Array(prefix.length + raw.length);
  signed.set(prefix);
  signed.set(raw, prefix.length);
  const key = await crypto.subtle.importKey(
    "raw",
    encoder.encode(secret),
    { name: "HMAC", hash: "SHA-256" },
    false,
    ["sign"],
  );
  return hex(await crypto.subtle.sign("HMAC", key, signed));
}

export default {
  async email(message, env) {
    if (!env.MAILBOX_INBOUND_URL || !env.MAILBOX_INBOUND_SECRET) {
      throw new Error("mailbox inbound service is not configured");
    }

    const raw = new Uint8Array(await new Response(message.raw).arrayBuffer());
    const timestamp = Math.floor(Date.now() / 1000).toString();
    const signature = await sign(env.MAILBOX_INBOUND_SECRET, timestamp, raw);

    const response = await fetch(env.MAILBOX_INBOUND_URL, {
      method: "POST",
      headers: {
        "content-type": "message/rfc822",
        "x-mailbox-timestamp": timestamp,
        "x-mailbox-signature": signature,
      },
      body: raw,
    });

    if (!response.ok) {
      const detail = await response.text().catch(() => "");
      // Keep the remote body out of logs; it may contain verification codes.
      console.error(
        JSON.stringify({
          event: "mail_inbound_failed",
          status: response.status,
          detail: detail.slice(0, 120),
        }),
      );
      throw new Error(`mailbox inbound rejected the message (HTTP ${response.status})`);
    }

    const result = await response.json().catch(() => ({}));
    console.log(
      JSON.stringify({
        event: "mail_inbound_forwarded",
        status: response.status,
        delivered: Number.isInteger(result.delivered) ? result.delivered : null,
        ignored: Number.isInteger(result.ignored) ? result.ignored : null,
      }),
    );
  },
};
