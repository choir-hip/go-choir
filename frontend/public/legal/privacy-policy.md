# Privacy Policy for Autoradio 1 and choir.news

Effective date: 2026-12-30

Published by: Choir Harmonic Intelligence Platform, Inc. ("we", "us")

Contact: 000@choir.news

## 1. What this covers

This policy covers the Autoradio 1 app for iPhone and Android and the website at choir.news, including the sign-in pages and the paper. It does not cover the websites of the sources that stories cite, the podcast publishers you listen to, Apple's services, or YouTube and Google's services. Those have their own policies.

Autoradio 1 is a radio that reads a news paper aloud. The paper is called Autopaper. Its stories are written by AI agents from cited web sources. You can listen without an account. With an account you get a personal edition, you can talk to it, and you get mail, files, a reader, podcasts, takes and a notebook on a computer that is yours.

Read this first. During the beta, every account is on the free tier. What you say or type to the radio goes to outside companies that run AI models, and some of them may keep it and use it to train their models. Section 5 says what is sent and what to do about it.

You must be 16 or older to use an account (section 11).

## 2. What we collect and why

### Listening without an account

Signed out, the app is listening only. It asks our server for the public front page and the stories. Our server receives your IP address and ordinary request details such as the app version. We do not ask for your name or email. A spoken or typed request cannot reach a model when you are signed out. If you ask the radio something, the app asks you to sign in or make an account.

### Creating an account

You make an account inside the app. We email you an 8-digit code and you type it in, to prove the address is yours; then the phone's own passkey screen makes a passkey. We collect your email address and the passkey. The passkey gives us a public key and some details about it, such as when it was made. The private key stays on your device. No person's account has a password, so we never see or store one. The one exception is an account we keep for Apple's App Review and Google Play's App Review, which signs in with a user name and password; we store that password only as a hash. That account cannot be deleted in the app; we delete it ourselves when App Review asks or no longer needs it (section 9). We use the email address to identify your account and for recovery. It is the same account on choir.news.

### Your computer

Every account has its own computer on our server. It is a virtual machine with its own disk. It holds what the app does for you: your edition topics, your play history, the notes and documents you make, files you import, your mail, your podcast subscriptions and your taps of "more of this" and "less of this". We use this to run the features you asked for and to personalise your edition.

### Listening history and your edition

While you are signed in, the app tells your computer what played, what you skipped and what you finished, with times. Your computer uses this so the radio does not repeat what you heard and so it can choose what comes next. Your edition topics and this history are also sent to an outside AI model each time the radio writes your next stretch. See section 5.

### Talking to the radio

If you turn on Voice and speak, the app turns your speech into text on your phone. The text of your request goes to your computer. It goes with the title and text of the page you have open (which can be a story, a document or a mail message), the last few lines of the conversation, your play queue, and a list of candidate stories. Your computer sends this to an outside AI model to write the answer. When you ask about your mail or files, that content goes too. Section 7 says exactly what is recorded and where.

### Podcasts

Podcast search and the charts go from your phone to Apple's podcast services, not through us. Podcast feeds and episodes are fetched from each publisher's own server, which can see your phone's IP address. We store the feeds you subscribe to and the episode you are playing so your computer can keep your library in step.

### YouTube

Connecting YouTube in Shows is optional. Nothing in the app needs it. If you connect, you sign in to Google on Google's own page and give Choir one permission: read-only access to your YouTube account (`https://www.googleapis.com/auth/youtube.readonly`).

Choir uses YouTube API Services to read, when you ask for them: your YouTube channel title and id, your playlists (including Liked videos), your subscriptions, recent uploads from the channels you subscribe to, and the results of a video search you type, along with ordinary YouTube metadata returned with those lists (such as descriptions, thumbnails, counts, durations, and embeddable or live-broadcast status). We show them in Shows next to your podcasts. We do not read your email, contacts, Drive, or other Google account data.

Choir never changes, posts to or deletes anything on your YouTube account, and never downloads video or audio streams from YouTube. Videos play in YouTube's own embedded player or in the YouTube app (or, while your phone is locked, through a matched public podcast episode when one exists). If you put a YouTube video on your Autoradio queue, the queue entry (its title, channel name, video id, watch link and start time) is kept like any other queue entry and goes where your queue goes (sections 2 and 5).

By using this feature you also agree to be bound by the YouTube Terms of Service (https://www.youtube.com/t/terms). Google's Privacy Policy is at https://policies.google.com/privacy. You can revoke Choir's access at any time, in Shows with Disconnect, or in your Google account at https://myaccount.google.com/permissions. Section 8 says what is kept and for how long.

### Takes

A take is a short recording of your voice, up to 60 seconds. It is uploaded only when you press Publish. After that it is offered to other Autoradio listeners. You can delete it at any time. A take that contains music or another person's recording will be removed. The microphone is asked for when you set up voice, turn on Voice, or record a take (section 7).

### Logs

Our servers keep logs so we can run the service and find faults. A sign-in service log line has the route, the result, the first two parts of your IP address, the first eight characters of your account id and a short hash of your session. It has no email, token or cookie. Our web server's access log is different: it holds the full IP address, the path and the user agent of every request. Our gateway logs searches that your computer's agents make, with the search text and your computer's id. The log line for a voice turn carries counts and sizes, not the text. The text of your requests and the answers is kept in your computer's event log (section 8), not in these server logs.

### What we do not collect

We do not use advertising, tracking or analytics software in the app or on the website. We do not collect your location. We do not read your contacts or photos. The app asks Apple and Google for no advertising identifier. We do not run a crash reporter. If you use TestFlight, the App Store, or Google Play, platform crash and feedback reports may reach us through Apple or Google under your device settings.

## 3. What stays on your phone

Speech recognition runs on your phone. Your audio is not sent to us, to Apple or to anyone else to be recognised.

The app can learn your voice from what you say to it, so the radio can tell you from a television. It keeps a voice profile on this phone: numbers taken from your speech, not the sound. It is never uploaded. Settings, Your voice, Forget my voice deletes it, and so does signing out.

Your sign-in key is in the iPhone Keychain on iPhone, or encrypted with a key in Android Keystore on Android, on this device only (excluded from device backup and transfer). If the app keeps a copy of your mail on the phone, it is encrypted with a device key. The paper's cached front page, your edition topics, your taps, your podcast library and your settings are kept in the app's own files.

The app keeps a short record of your recent voice turns on your phone, in its own storage: the words it heard, what it did and when. It keeps the newest 20 turns and none older than 30 days. It does not save the sound of your voice. The record is not uploaded. It is deleted when you sign out or delete the app.

## 4. What is sent to our servers

When you are signed in, the app sends the following to your computer on our server over HTTPS:

- the text of your spoken or typed requests, with the context listed in section 2;
- what you played, skipped and finished;
- your edition topics, and the time zone and local time of your phone;
- your taps of "more of this", "less of this" and mute;
- your podcast subscriptions and the episode you are playing;
- documents and books you import, files and notes you make, and mail you read or write;
- a published take, if you publish one;
- if you connect YouTube: your request to connect and to disconnect, and the requests for your playlists, subscriptions, recent uploads and searches. Our server makes these requests to YouTube for you, with your sign-in permission, and keeps a copy of the answers for a short time (section 8). The YouTube sign-in token stays on our server. It is not sent to your phone, to your computer or to any AI model.

We do not send your microphone audio to our servers, except in a take you publish.

## 5. Outside services that process data

### AI models, and what they may do with your data

During the beta, every account is on the free tier. What you say or type to the radio, and the content sent with it, goes to outside companies that run AI models. That content is the page you have open, the last few lines of the conversation, your topics and what you recently heard, and your mail or files when you ask about them. Some of these companies may keep it and use it to train their models. Do not put anything into the app that you would not want used that way. A paid tier with stronger protections is planned. It is not available yet.

Deleting your account does not delete what these companies already hold, and we cannot promise that they will delete it. Each of them follows its own terms.

### The list

We use outside services to run the product. They process data on our behalf. The list changes as we change providers. We update this list before a new provider receives data.

These are the categories, and the providers in our code on 2026-11-24. The AI model providers are as of 2026-12-10, and YouTube as of 2026-12-20.

- AI models that write answers and stretches of radio. They get your spoken request text and the context above, your edition topics, time zone, local time and a list of stories you recently heard. For work on your computer, such as documents, your edition and research, they get the instructions and content of that work. Providers today: River (DeepSeek models); Amazon Web Services Bedrock (Anthropic Claude models); OpenRouter; OpenAI (ChatGPT models); OpenCode; Synthetic.
- AI model for quick decisions. It gets the text of your request and a line saying what is playing. Provider today: OpenRouter.
- Web search. It gets search queries written by agents on your computer, which can include your topics. Providers today: Keenable, Brave, Serper, Parallel, Tavily, SerpAPI, ChatGPT search, and SearXNG, our own search server, which passes the query on to public search engines such as Google, Bing and DuckDuckGo.
- Email delivery. It gets your email address and the body of messages we send for recovery, web sign-in and the Mail feature. Provider today: Resend.
- Model file hosting. It gets your phone's IP address and which model file you asked for. Provider today: Hugging Face.
- Podcast search and charts. They get the search text you type. Provider today: Apple.
- YouTube. Only if you connect it. Our server sends Google the sign-in token you granted and your requests (for your playlists, subscriptions, recent uploads, or the text of a video search you type). Provider today: Google (YouTube API Services), as of 2026-12-20. See the YouTube part of section 2.
- Hosting. It holds everything stored on our server. Provider today: OVH (bare-metal server, in the United States).

You agree to this when you create an account: the create-account screen says it above the button, with a link to this policy. Listening to the paper needs no account and sends none of your content to a model. If you no longer agree, delete your account (section 9).

We do not sell your data. We do not share it for advertising. We do not use the information we get from YouTube API Services to train AI models, and our server does not send it to the AI model providers above. The one way some of it can reach them is a YouTube video you put on your own queue, as the YouTube part of section 2 says. Apart from the public search engines that SearXNG passes queries to, we share your data only with the providers above, to run the product, and where the law requires it.

YouTube also reaches you directly. A YouTube video you play, in Shows, on the radio stage, or on a page of choir.news that shows a source, is shown in YouTube's own player. When it loads, YouTube receives your IP address and may set its own cookies, under Google's Privacy Policy (https://policies.google.com/privacy). You can revoke Choir's access to your YouTube account at https://myaccount.google.com/permissions.

## 6. AI-written content and its sources

The stories in Autopaper are written by AI agents. They fetch public web pages and feeds, then write a story that cites those sources. Each story shows its sources as links. Stories can be wrong. Check the sources before you rely on a story. The agents can make mistakes in facts, names and summaries. To report a problem with a story, write to 000@choir.news.

Stories are public. They are not personal data about you unless a story is about you.

## 7. Voice

Plainly:

- Voice is off when the app opens. It turns on only when you tap the Voice control.
- When Voice is on, the microphone is open. With the screen locked, the microphone can stay open and your phone shows its microphone indicator. Voice turns itself off after three minutes of silence from you. You can turn it off at any time.
- Your speech is turned into text on your phone. The audio is not sent to us or to Apple for recognition.
- The text of your request goes to your computer and to the AI models in section 5, as described in section 2.
- Your computer writes the text of your request and the answer on its event log. The log is kept for the life of the computer (see section 8).
- The app keeps a short record of your recent voice turns on your phone, without the sound, as described in section 3.
- The app asks for the microphone and speech recognition permission when you set up voice (the first-run microphone check or learning your voice), turn on Voice, or record a take. If you say no, the radio, paper, reader and podcasts still work.

The app downloads voice and language model files to your phone. They are data files, not programs. The app downloads them only after you agree, and it shows the size first. The files come from Hugging Face today.

## 8. How long we keep data

- Email address and passkey public key: until your account is deleted (section 9).
- Sign-in sessions: until they expire (up to 30 days for the refresh session) or you sign out.
- Email codes (the code we mail to create an account, and email sign-in on choir.news): codes expire in 10 minutes, and the attempt records are removed after 24 hours. Recovery links expire in 15 minutes. A link's record, with the email address it was sent to, can stay in the sign-in database after that: we do not yet delete these records on a schedule. When we delete an account, we delete the recovery records sent to its address.
- Your computer's working data (documents, files, mail, notes, play history): until your account is deleted.
- The event log of your computer, including the text of your requests and answers: for the life of the computer. It is sealed under a key that belongs to the computer. We do not edit it. It is removed when your computer is destroyed, as in section 9.
- Server logs (our host's request, service and sign-in logs): deleted after 21 days by a daily job. If the disk is nearly full they can be deleted sooner; if the job fails or the server is off for some days, later. A person's own computer and the logs on it follow the computer (above).
- The record of your recent voice turns on your phone: the newest 20 turns, none older than 30 days, and all of it removed when you sign out or delete the app.
- YouTube sign-in token, connected channel identity, and cached YouTube data: kept only while YouTube is connected. The sign-in token (stored encrypted on our server) and your connected YouTube channel title and id are kept while the connection stays active. The cached copy of what YouTube returned (your playlists, subscriptions, recent uploads and search results) is removed 30 days after we fetched it: an hourly job deletes expired copies, and an expired copy is never shown. The connection itself ends, and the token and connected channel identity are cleared and revoked, after 30 days without a fresh read from YouTube for you. When you press Disconnect in Shows, we ask Google to revoke the token, delete the token, channel identity and everything cached from YouTube at once, and stop reading from YouTube. If Google does not answer our revoke request, we still delete our copy, and you can revoke access yourself at https://myaccount.google.com/permissions. A YouTube video you queued stays in your queue until you remove it or sign out. We also keep a small record that a disconnect or expiry happened (a random id, your account's opaque id, the time and whether Google confirmed the revoke), with no name, email or YouTube data, until 30 days after the cleanup is confirmed.
- Data held by outside providers: set by each provider. We cannot promise they delete it.

## 9. Deleting your account

You can delete your account yourself, in the Autoradio app (Settings, Account, Delete account) or at https://choir.news/account/delete. You confirm with your passkey. If you cannot sign in, write to 000@choir.news from the email address of the account and we will help you get back in, so that you can delete it. Everyone else deletes their account this way. The one account we keep for App Review (section 2) cannot be deleted in the app or on the web: its Delete page says so and explains how to try deletion with a new account. We delete that account ourselves, on request or when it is no longer needed.

When you confirm:

- You are signed out on every device at once, and every session and key for the account stops working. From then on your passkey only lets you cancel the deletion.
- Your computer is stopped and can no longer reach AI models, and your published takes are no longer played.
- For 72 hours nothing is removed. After that the removal begins as soon as our systems can start it; if your computer is in the middle of maintenance or of work on its own software, it waits until that has ended.
- Until the removal begins, you can keep your account: sign in with your passkey and choose Cancel deletion. Once the removal has begun it cannot be undone.

The removal deletes from our servers: your YouTube connection (we ask Google to revoke the token; whether or not Google answers, we delete the token, every copy of YouTube data we cached and our record of the connection); your account, your email address and your passkeys; your computer with its disk, its stored history (including the log of your requests and answers) and the key that seals it, and everything on it (documents, files, mail, notes and play history), with no archive kept; your mail and its address; your synced documents and the record of the web pages your computer saved; and your takes, their words and their audio.

What stays:

- Stories that Autopaper already published stay public, including any of your words they quote. They never carry your name or email address, and the pen name that pointed to your account is taken off the story as it is shown.
- For each take you published, a bare record that it existed, without its words or its audio.
- Copies of web pages your computer read can stay in our shared store, no longer linked to your account.
- A short receipt that the deletion happened: a job number, dates and counts, and a one-way code made from the random number that identified your account. It holds no name or email address.
- Some internal records keep that random number, with no name or email address: records of updates to your computer's software, and the stories you proposed for publication, with their titles and sources.
- Our server logs, for as long as section 8 says.
- Mail you sent or received stays with the people on the other end and with our mail provider.
- Our encrypted off-site backups can hold a copy of your account for about ten days, longer if the clean-up of old backups fails, and it is deleted with them. We keep a list of deletions that have begun or finished, under one-way codes rather than names or addresses, and each backup run copies it (a run that cannot is reported as not a good backup). If we ever restore a backup, we carry out those deletions again before the restored server is used. If our server were lost entirely, a deletion that began after the last backup would not be on the copied list, and you would need to delete the account again.
- Deletion does not remove data already sent to outside AI model providers. Section 5 says why.

You can also sign out at any time. Signing out removes the key and your local data from the phone.

## 10. Your choices and rights

You can see, change and delete much of your data in the app. You can ask us for a copy of the data we hold about you, to correct it, or to delete it, by writing to 000@choir.news. You can withdraw your agreement to AI processing by deleting your account (section 9), and you can turn the microphone off in your phone's Settings.

If you live in the European Economic Area, the United Kingdom, California or another place whose law gives you rights over your personal data, you have the rights that law gives you. These usually include access, correction, deletion, a portable copy, objection to some processing, and a complaint to your data protection authority. We do not use your data for advertising and we do not sell it. We reply within the time the law sets. We make no claim of certification.

## 11. Children

Autoradio 1 is for people 16 and older. Do not make an account if you are under 16. We do not knowingly collect personal data from anyone under 16. The App Store and Google Play age rating is 16+, because the news covers war, crime and other mature subjects. If you believe a child has given us personal data, write to 000@choir.news and we will delete it.

## 12. Security

- Sign-in uses passkeys. No person's account has a password to steal or reset. One account kept for App Review has a password, stored on our server only as a hash; we can switch its sign-in off at any time, and we delete that account ourselves (section 9).
- The app talks to our server over HTTPS.
- Your sign-in key on the phone is in the iPhone Keychain on iPhone, or encrypted with a key in Android Keystore on Android, on this device only (excluded from device backup and transfer).
- The event log of your computer is sealed under a key that belongs to the computer.
- Each account's computer is a separate virtual machine with its own disk. Provider keys are held by our gateway and are not given to computers. We operate the server, so the operator can reach the data it holds. Today one person operates it: the founder of Choir Harmonic Intelligence Platform, Inc.
- We do not claim any security certification. No system is perfectly secure.

Cookies at choir.news: the sign-in service sets cookies for sign-in only. They are choir_access (5 minutes), choir_refresh (up to 30 days), choir_accounts (up to 30 days, for switching accounts) and choir_signin_attempt (10 minutes, for email sign-in). All are secure and HttpOnly; the session cookies are SameSite=Lax and the sign-in attempt cookie is SameSite=Strict. We set no advertising or tracking cookies.

## 13. Changes to this policy

We will put the new date at the top and, for a material change, show a notice in the app and on choir.news before it takes effect. The list of providers in section 5 changes more often than the rest. Earlier versions are kept in the public history of https://github.com/choir-hip/go-choir (the file frontend/public/legal/privacy-policy.md).

## 14. Contact

Write to 000@choir.news, or by post to:

Choir Harmonic Intelligence Platform, Inc., c/o Yusef Mosiah Nathanson, 1414 Andover St, Tewksbury, MA 01876.
