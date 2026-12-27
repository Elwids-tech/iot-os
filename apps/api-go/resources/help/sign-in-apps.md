---
{
  "slug": "sign-in-apps",
  "title": "Sign in to other apps with your account",
  "section": "Your account",
  "contexts": [
    "settings.sign-in-apps"
  ],
  "keywords": [
    "sign-in app",
    "sign-in apps",
    "single sign-on",
    "sso",
    "openid",
    "openid connect",
    "oidc",
    "oauth",
    "grafana",
    "wiki",
    "issuer",
    "client id",
    "client secret",
    "return address",
    "redirect uri",
    "callback",
    "sign out",
    "approve",
    "disconnect"
  ],
  "required_capabilities": [],
  "revision": 1,
  "summary": "Your team's other tools, such as Grafana or a wiki, can sign people in with their account here. An administrator adds the app once; members approve it the first time. The app learns who you are and gets no access to devices or data.",
  "questions": [
    "How do I let my team sign in to Grafana with their account here?",
    "What does an app learn when I sign in to it?",
    "How do I stop an app from using my account?",
    "Why can't someone sign in to our app?",
    "How do I replace an app's secret?"
  ]
}
---
## Purpose
Sign-in apps are other tools that people sign in to with their account here, so they need no extra password. An app learns your name, your email and an identifier. It cannot see devices or data, or do anything here.

## Before you start
Your platform must offer sign-in apps: if **Settings** has no **Sign-in apps** page, either it does not or you may not manage them. The other tool must support OpenID Connect, sometimes called OAuth or single sign-on.

## Steps
1. **Find the app's return address.** Look in the app's sign-in settings or its documentation. It may be called a redirect or callback URL.
2. **Add the app.** Open **Settings**, then **Sign-in apps**, and select **Add app**. Enter a name people will recognize, say where the app runs, and paste the return address.
3. **Copy the values into the app.** You see the issuer, the client ID and, for an app on a server, a secret. Copy the secret now: it is not shown again.
4. **Try it.** Open the app and sign in. The first time, a page names the app and what it learns. Select **Sign in**, and you are back in the app.
5. **See who signed in.** In the app's menu on **Sign-in apps**, select **Who signed in**.
6. **Replace the secret.** If it may have leaked, select **Replace secret**. The old one stops working at once, so paste the new one into the app straight away.
7. **Turn the app off or remove it.** **Turn off** stops every sign-in until you turn it on again. **Remove** is for good.
8. **Sign out of both.** Under **Signing out (optional)** in the app's settings you can give the addresses the app may send people to after they sign out here, and an address that is told when somebody's sign-in ends.
9. **Disconnect an app from your own account.** Open your user menu, choose **Security**, and find **Apps you sign in to**. Select **Disconnect**.

## Expected result
Members of your organization open the app, choose to sign in with their account here, and are in without another password. Someone who leaves the organization can no longer sign in to it.

## Troubleshooting
- **"This app is not set up correctly".** The app sent a return address that is not registered. Compare the two exactly, including the port and any slash at the end.
- **"You cannot sign in to" the app.** Only members of the organization that added it can. The person may be signed in here with another account: they can select **Use another account**.
- **The app says the client or the secret is wrong.** Paste the client ID again. If the secret is lost, replace it.
- **Still signed in to the app after signing out here.** The app keeps its own session. Sign out in the app too, or give it a sign-out notice address if it supports back-channel logout.
- **"Sign-out notice failed".** The app did not accept the last notice. Open its settings to see what it answered.
- **You cannot turn an app on.** The platform turned it off. Ask your platform administrator.

## Related guides
[Sign in with two steps](/help/two-step-sign-in) · [Connect an external application](/help/integrations) · [Invite people and manage roles](/help/members)
