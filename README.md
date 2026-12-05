# lldap-self-service

**A signup form that lets people create their own LLDAP account.**

lldap-self-service is one static binary and one YAML file.
It talks to LLDAP as an LLDAP admin, and stores nothing itself.

Designed to get up-and-running quickly.
A minimal configuration will serve a default signup form using only built-in LLDAP attributes.
Configure fully to customize the signup fields, automatically join new users to groups, set cleanup rules for abandoned signups, run custom, event-based scripts, etc.

Integrate with Authelia to handle password resets, or configure your own handler.

*Requires LLDAP.*
*Written against LLDAP 0.6.3 and Authelia 4.39.28; earlier versions are not checked.*
*Building it requires Go 1.25 or later.*

## Why

LLDAP has no way for a person to create their own account: an admin creates each user and passes on a password, or sets a random one and asks the person to reset it.
lldap-self-service is the form that does that step for them.

**Accounts without an admin in the loop.** New users can request an account using the signup form served by lldap-self-service, and the service creates the user in LLDAP with any configured groups and custom attributes.
The password can be set directly in the form, or set via confirmation email through the LLDAP server, through an Authelia integration, or using a custom command.

**Access stays with the admin.** A signup gets only the groups the config names, by default none, so it can sign in but reaches nothing until an admin adds it to the groups that applications check.

**Abandoned signups go away.** With cleanup on, a signup that was not approved within a set time is deleted.
Approving someone is an ordinary change in LLDAP, such as adding a group, so there is no separate approval step to keep in sync.

**Your own steps around each account.** A custom command can refuse a signup, such as one from an address you have blocked, tell you when someone signs up, or set the person up in another system, and a cleanup can run one before and after each deletion to undo that.
A program can also take the place of the email, for an installation that gives out passwords some other way.

## Quick start

Create an LLDAP user for the service and add it to `lldap_admin`, since only LLDAP admins can create and delete users.
Put its password in a file only the service can read.

Then set up the program that sends the email with a link to set the password: LLDAP itself, or Authelia, for an installation that signs people in with Authelia.
"The password step" explains these, a custom command, and the others.

### LLDAP

Turn on LLDAP's password reset in LLDAP's own config: `enable_password_reset = true` under `[smtp_options]`, with the mail server it sends through, and `http_url` set to LLDAP's address as people reach it, which the link in the email uses.

Write `/etc/lldap-self-service/config.yaml`:

```yaml
lldap:
  url: http://127.0.0.1:17170
  username: svc-signup
  password_file: /etc/lldap-self-service/lldap-password

password:
  method: lldap
```

The person gets LLDAP's password reset email, with a link to LLDAP's page for choosing a password.

### Authelia

Authelia must use LLDAP as its user backend, with password reset enabled and a notifier that sends email; LLDAP's own reset is then not needed.

Write `/etc/lldap-self-service/config.yaml`:

```yaml
lldap:
  url: http://127.0.0.1:17170
  username: svc-signup
  password_file: /etc/lldap-self-service/lldap-password

password:
  method: authelia

authelia:
  url: https://auth.example.com
```

`authelia.url` is Authelia's address as people reach it, exactly as an `authelia_url` in Authelia's session cookie configuration, port included.
The person gets Authelia's "Reset your password" email, and chooses their password on the page they already sign in on.

### Starting it

Either config uses only LLDAP's built-in attributes, so nothing in LLDAP's schema or groups changes.

```console
$ lldap-self-service serve
time=... level=INFO msg=serve listen=127.0.0.1:8080 cleanup_after=0s
```

Proxy a name such as `signup.example.com` to `127.0.0.1:8080`, and open it: the form asks for a username, an email address, a first name, and an optional display name and last name, unless `signup.form` lists other fields.
After a signup, the log shows

```
time=... level=INFO msg=signup user=alice email=alice@example.com addr=192.0.2.10 outcome=created
```

and Alice gets the email with the link to set a password.

`lldap-self-service show-config` prints the config as the service uses it, with every default filled in and marked, which shows what a short config leaves to defaults.

## Commands

Each command reads the config file named by `-config`, which defaults to `/etc/lldap-self-service/config.yaml`.

| Command | What it does |
|---|---|
| `setup-lldap` | Creates in LLDAP what the config names and LLDAP lacks: the attribute in `signup.time_attribute`, each attribute in `signup.attributes` or filled by a field in `signup.form`, and each group in `signup.groups`. A config that sets none of them needs no `setup-lldap`. It prints each thing it creates and leaves the rest as they are, so it is safe to run again. |
| `serve` | Serves the form, over HTTPS too if `tls` names a certificate, and, if `cleanup.after` is set, runs cleanup; `SIGHUP` reloads the config (see "Reloading the config"). It refuses to start only if the config itself is wrong, or the certificate can't be read; if LLDAP, or Authelia with that method, does not answer, LLDAP lacks something the config names, or a program the config runs is missing, it logs a warning and starts, and what needs the missing piece fails until it is fixed: signups, or, while LLDAP lacks what the config names, cleanup, which then deletes nothing. |
| `check` | Checks the config, that LLDAP has everything the config names, that the password step can run (LLDAP's password reset is on, Authelia answers, or the service can sign in to LLDAP's LDAP port), and that every program the config runs exists, and exits non-zero if anything is wrong. |
| `show-config` | Prints the config as the service uses it, and exits. Every setting that has a value is printed, with a comment on each value the file leaves out: a default, or a value taken from another key, such as `authelia.url` from `login_url`. A setting the service ignores, such as a cleanup hook with cleanup off, says so. The output loads as a config with the same settings, so two outputs can be compared to see what an edit changed. It reads only the config file, not LLDAP or the password file, so it works whether or not LLDAP answers. |
| `health` | Exits 0 if the service answers its own `/health` at the config's `listen` address, for a container's health check; where it serves HTTPS only, over HTTPS, without checking the certificate. It contacts no LLDAP or Authelia. |
| `version` | Prints the version, and takes no config. |

`serve` never changes LLDAP's schema or groups; only `setup-lldap` does, so what the service may change is visible from the commands you run.

## How it works

### A signup

The form's fields are the ones `signup.form` lists, in that order, and each is named by the LLDAP user attribute it fills, as LLDAP names it.
In LLDAP everything a user has is an attribute: `user_id`, `mail` and `display_name` are built in, LLDAP creates `first_name`, `last_name` and `avatar` in every directory, and you can add your own.
The service handles those six itself, as described below, and fills any other attribute from a line of text.
Left out, the form takes a username, an email address, a first name and, optionally, a display name and a last name.
Every form has the username and the email address, `user_id` and `mail`, since LLDAP cannot create a user without them.
A username must be 2 to 32 letters, digits, dots, hyphens or underscores, starting with a letter or digit, and is stored lower-cased, since LLDAP stores user IDs that way. The pages show it as typed, and a sign-in takes it in any case.
The field asks browsers not to fill it in, since a browser that does fills it with a saved email address.
The display name is how applications show the person, such as through the `name` claim of an OpenID Connect provider that reads LLDAP, and is the username as typed, with its capitals, if left blank or not on the form; the first and last names go into LLDAP's built-in `first_name` and `last_name` attributes.
A photo, if the form has that field, may be a JPEG or PNG of up to 10 MB; the service scales it to fit 512 pixels a side, turns it upright as the camera recorded, and stores it as LLDAP's `avatar`.
A field for an attribute of your own is a line of text, up to 100 characters.
With `password.method: form`, the form also has a `password` field, which is not an attribute but the password itself; see "The password step".

The service checks that the username and email address are free before creating anything.
A taken username gets a message beside the field, so the person can choose another.
An email address that already has an account gets a dialog over the form, pointing to the sign-in page if `login_url` gives one, since that person most likely needs to sign in or reset their password rather than sign up; its Cancel button returns to the form to change the address.
The form therefore tells anyone who types an address whether it has an account; see [docs/agents-design.md](docs/agents-design.md) for why, and what would hide it.

If both are free, the service:

1. runs the `hooks.signup.pre` program, if there is one, which can refuse the signup;
2. creates the user, with no password, and with the names, every attribute in `signup.attributes`, and the time of the signup if `signup.time_attribute` names an attribute for it;
3. adds the user to each group in `signup.groups`;
4. runs the password step, which gives the person a way to set a password, usually by email;
5. runs the `hooks.signup.post` program, if there is one.

A signup either completes or leaves nothing behind: if a step after the user is created fails, the service deletes the user again, so the person can try again with the same username.
The exception is a step whose `on_failure` is `keep`, which the password step and the post hook can be given: the user then stays as it is.

### The password step

The password step is what gives a new user, created with no password, a way to set one.
`password.method` chooses it:

| Method | What the person gets |
|---|---|
| `lldap` | LLDAP's own password reset email, with a link to LLDAP's page for choosing a password. |
| `authelia` | Authelia's "Reset your password" email, with a link to Authelia's page for choosing a password, for an installation that signs people in with Authelia. |
| `command` | Whatever a custom command does: it gets the new user, and may send mail of its own, open a ticket, or anything else. See "Programs and hooks". |
| `form` | The password they typed on the form, so they can sign in at once, with no email needed, as on a closed network. |
| `none` | Nothing: the account has no password until an admin sets one, and the page tells the person so. |

The two email based methods, `lldap` and `authelia`, also prove the address belongs to the person, since only they can follow the link; with `command`, that is up to the program, and with `form` and `none` nothing proves it.

If this step fails, the service deletes the user, so the person can try again; with `password.on_failure: keep`, the user stays, without a way to set a password, and the page says setting up its password failed.
A kept user keeps its username, so the person cannot sign up again with it; an admin can set the user a password or delete it, and cleanup deletes it if it matches the pending rule.

**LLDAP.** LLDAP sends the email with its own mail settings, so turn on its password reset with `smtp_options.enable_password_reset` and give it an SMTP server; `check` reports it if the reset is off.
LLDAP builds the link from its own `http_url` setting, so `lldap.url` can be an internal address.
Its link is valid for 10 minutes, and leads to LLDAP's web interface; LLDAP 0.6.3 does not let you change either.
LLDAP answers a reset request with OK whether or not it found the user, so that its reset page cannot be used to find out which usernames exist; an OK therefore means LLDAP took the request, not that it sent mail.

**Authelia.** The service calls Authelia at `authelia.url`, and Authelia builds the link in the email from the address it was called at, so `authelia.url` must be the address people use to reach Authelia, not an internal one.
Like LLDAP, Authelia answers OK whether or not it found the user; if Authelia cannot find a new user, as happens when its `users_filter` excludes them, every signup looks successful and nobody gets an email.
Authelia's link is valid for 5 minutes by default, which suits a reset someone just asked for but not an email that may sit unread for a while.
Raise it in Authelia's configuration with `identity_validation.reset_password.jwt_lifespan`, say to `1h`; the form also tells people how to ask for a new link if theirs has expired.

**Form.** LLDAP accepts a password in plain form only over LDAP, so the service sets it through LLDAP's LDAP port at `lldap.ldap_url`, signed in as `lldap.username`.
LLDAP's web API takes a new password only as messages of the protocol its own pages run in the browser.
Use `ldap://` where the service and LLDAP share a host or a private network, and `ldaps://`, with LLDAP's `ldaps_options` turned on, where the password crosses a network other machines can see.
The LDAPS certificate must be for the URL's host and trusted by the system; for a private CA, set `SSL_CERT_FILE` to a bundle holding it, which is also how to give the image one.
That bundle replaces the system's for every connection the service makes, so it must also hold the CA of Authelia's address, if the service calls Authelia over HTTPS.
The form asks for the password twice and takes it exactly as typed, spaces included, with at least 8 characters, the minimum LLDAP's own pages require.
A page shown again after an error asks for the password again, since the service never sends a password back to the browser, and no program the config runs is given it.
Nothing checks the email address, so someone can sign up with an address that isn't theirs.
Its owner then can't sign up, since LLDAP allows each address on one account, and can take the account over with "Forgot your password?".
What a signup can reach is still decided by the groups an admin gives it, and cleanup still deletes signups nobody approved.

**The sign-in link.** The form links to a sign-in page, for people who already have an account, if `login_url` is set; with a method other than `authelia` there is no default, and the form shows no link.
With `authelia`, Authelia's address is usually also where people sign in, so set either key and the other follows: `login_url` defaults to `authelia.url`, and `authelia.url` to `login_url` without its query.
That lets the link carry where Authelia sends people after they sign in, as in `https://auth.example.com/?rd=https%3A%2F%2Fphotos.example.com`, while the service calls Authelia at `https://auth.example.com`; a query inside the `rd` address must be URL-encoded, as Authelia reads it.
Set both only if the link goes somewhere other than Authelia, such as a homepage in front of it.

### Limits on signups

The service limits attempts per client address and in total, over a sliding window, so a script cannot fill the directory; an attempt over a limit gets a "try again later" page.
Behind a reverse proxy, every request comes from the proxy's address, so list the proxy in `trusted_proxies` and the service takes the client's address from `X-Forwarded-For` instead.

With the `authelia` method, Authelia also limits reset requests per address, by default to 5 in 10 minutes, and every reset request comes from this service's address.
If Authelia refuses one, the signup is undone and the person is asked to try again in a few minutes; for more signups than that, raise `server.endpoints.rate_limits.reset_password_start` in Authelia.
LLDAP 0.6.3 has no such limit.

The form refuses posts from other websites, so a page elsewhere cannot make its visitors' browsers sign people up.

### The pages' text

The service has two pages: the signup page, with the form, and the confirmation page, shown after a completed signup.
Each page has a fixed set of places where the config can replace the text, and each place has one config key.
The diagram shows each place with its key:

```
[ header ]                          [ header ]
Sign up              <- title       Account created      <- title
[ intro ]                           Check alex@example.com for an
  Username                          email with a link ...  <- message
  Email address                     [ footer ]
  [ Sign up ]        <- button
Already have an account? Sign in.   <- signin
[ footer ]
```

The keys of the signup page are under `page.signup`, and those of the confirmation page under `page.signup_confirmation`.
A key's value is plain text.
To put HTML at a place, set the key with `_file` added to its name instead, such as `header_file`, to the path of a file that contains the HTML.
The two pages have separate keys, so the confirmation page can have a different header; to show the same header on both, set both `header_file` keys to the same file.

```yaml
page:
  signup:
    title: Join example.com
    header_file: header.html
    intro: One account signs you in to everything here.
    button: Join
  signup_confirmation:
    title: Welcome, {{.Username}}
    header_file: header.html
    message_file: welcome.html
```

Text is shown as text: a `<` in it appears as a `<`.
A file is HTML of your own and is put on the page as it is.
An `<img>`, a font or a linked stylesheet in a file loads only from the sources the config allows; see "Images, fonts and stylesheets".

Both can hold placeholders, which the service fills in with the person's input:

| Placeholder | Value |
|---|---|
| `{{.Username}}` | The username as typed. LLDAP stores it in lower case, and a sign-in takes it in any case. |
| `{{.Email}}` | The email address. |
| `{{.DisplayName}}` | The display name, or the username as typed if none was given. |
| `{{.LoginURL}}` | `login_url`, or nothing if the config has none. |
| `{{.CommandMessage}}` | With `password.method: command`, the first line the password program wrote to standard output; nothing if it wrote none, and with every other method. |

The first three are meant for the confirmation page.
On the signup page nobody has an account yet: they are empty when the form is first shown, and hold what the person typed when the form is shown again with an error.
`{{.LoginURL}}` is the same on both pages.
`{{.CommandMessage}}` is always empty on the signup page.
The syntax is that of Go's templates, so a file can also show a part only when a value is set:

```html
<p>Thanks, <strong>{{.DisplayName}}</strong>. We sent a link to {{.Email}}.</p>
{{if .LoginURL}}<p>Once your password is set, <a href="{{.LoginURL}}">sign in here</a>.</p>{{end}}
```

A value is escaped wherever a placeholder puts it, so a person's input cannot add markup to your file.
A value that cannot be shown, such as a path to a file that is missing or a placeholder with a misspelled name, is an error when the service starts, in `check`, and on a reload, which then keeps the running config.

With `password.method: command`, the confirmation page shows the password program's line as its message.
If you set `message`, the page shows `message` and not the line, so put `{{.CommandMessage}}` in `message` where the line belongs; a `message` without it never shows the line, even when the line is the person's password.
If the password step fails and `password.on_failure` is `keep`, the page says the account was created but setting up its password failed, and `message` is not shown.
The messages under fields and above the form, such as "That username is taken", are fixed.

### Images, fonts and stylesheets

A file of HTML can use an image, a font or a stylesheet, and the browser loads each one only from a source the config allows.
There is one list of sources per kind:

```yaml
page:
  sources:
    images: [self, data, https://cdn.example.com]
    fonts: [self]
    stylesheets: [self]
```

A source is one of three things:

| Source | Allows |
|---|---|
| `self` | The address the page itself came from: the same scheme, host and port. |
| An origin, such as `https://cdn.example.com` or `http://10.0.0.5:8080` | That scheme, host and port. It has no path after it, and no `*`. |
| `data` | A `data:` URL, where the image or font is written into the page or stylesheet itself. Images and fonts only. |

A list left out is `[self]`, and an empty list, `[]`, allows no source of that kind.
The service enforces the lists by sending them to the browser in the page's `Content-Security-Policy` header, which also allows the page's own styles and its one script, and refuses everything else, such as scripts of yours and frames.

Five things follow from how browsers apply the lists:

- `self` covers the files the service serves itself from `page.assets.directory` (see "Files beside the pages"), and any file a proxy in front serves under the same name as the pages.
- A font or image that a linked stylesheet loads is checked against the font or image list, not the stylesheet list. A stylesheet from one address that loads fonts from a second needs each address in its own list.
- A page served over HTTPS does not load a font or stylesheet from an `http://` origin, whatever the list holds; the browser refuses the mix.
- A `<style>` element in a file works whatever the stylesheet list holds; the list is for `<link rel="stylesheet">`.
- An `<svg>` drawing written out in a file is part of the page, not a load, so it is shown whatever the image list holds; the list is for an `<img>` and for anything the drawing itself points to at another address.

A source you list is one you trust.
A stylesheet from it can change how the form looks, and whoever runs it sees the address of each person who opens the page.

### Files beside the pages

The service can serve a directory of your files, such as a logo, a font or a stylesheet, so the HTML in your page text can use them with no other server:

```yaml
page:
  assets:
    directory: assets
    url_path: /assets
```

`directory` is the directory that holds the files; a relative path is relative to the config file's folder.
`url_path` is where they are served, `/assets` unless you give another: with the config above, `assets/logo.png` beside the config is at `/assets/logo.png`.
A file of HTML points to it without the leading slash, so the address still works behind a proxy that serves the pages under a path of its own:

```html
<img src="assets/logo.png" alt="Example">
<link rel="stylesheet" href="assets/site.css">
```

The files come from the pages' own address, which the source `self` allows, so the default lists in `page.sources` need no change.

What the service does with the directory:

- Everything in it is public. Anyone who can open the signup page can fetch any file in it by name.
- A file is read each time it is asked for, so a changed or added file needs no reload. This differs from the files of page text, such as a `header_file`: those are read at start and on each reload, so a change to the HTML that points to an asset needs a reload even though the asset does not.
- A file whose name starts with a dot, or that is in a directory whose name does, is not served, and neither is a link that leads out of the directory. Directories are not listed.
- A stylesheet, an image or a font is sent as what its name's ending says: `.css`, `.svg`, `.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`, `.avif`, `.ico`, `.woff2`, `.woff`, `.ttf` or `.otf`. A file with any other ending is sent as a download, so an HTML or script file put there does not run.
- A directory that does not exist is an error when the service starts, in `check`, and on a reload, which then keeps the running config.

### Styling the pages

The pages come with default styles, and a stylesheet of yours can add to them or take their place:

```yaml
page:
  stylesheet:
    file: style.css
    mode: merge
```

`file` is a file of CSS, which the service puts into both pages after their own CSS.
A relative path starts from the config file's folder.
The file is read when the service starts and on a reload, so a change to it needs a reload.

`mode` is `merge` or `replace`, and defaults to `merge` if not set:

- `merge` keeps the default styles, and every rule in your file wins over them.
- `replace` leaves the default styles out, so your file styles the pages from plain HTML. See "Replacing the default styles" below.

With `merge`, the quickest way to change the pages' appearance is to set the CSS variables:

```css
:root {
  --accent-color: #b45309;
  --width: 30rem;
}
```

A file that contains `</style` is an error, because it would end the `<style>` element the service puts the CSS in: the service prints the error and does not start.
What a stylesheet loads, with `url()` or `@import`, is subject to `page.sources`, like the rest of the page.

A `<style>` element in a file of page text also works, for a rule that belongs to one page.

The variables, set on `:root` as above:

| Variable | Default | What it sets |
|---|---|---|
| `--background-color` | the browser's page background | The page's background, and the dialog's. |
| `--text-color` | the browser's text colour | The text. |
| `--muted-color` | the text colour at three quarters strength | A field's hint. |
| `--border-color` | the text colour | The border of the message above the form, and of the dialog. |
| `--error-color` | `#c62828` | The message under a field that is wrong. |
| `--accent-color` | `#1d4ed8`, and `#2563eb` in the dark theme | The Sign up button, with darker shades of it when the pointer is over the button and when it is pressed, and the ring around it when it has the keyboard's focus. |
| `--accent-text-color` | `#fff` | The Sign up button's text. The button's background is `--accent-color`. |
| `--radius` | `0.375rem` | How round the corners are: the button's, and in proportion the message's and the dialog's. |
| `--font` | `system-ui, sans-serif` | The font. |
| `--width` | `26rem` | The page's width. |
| `--button-width` | `100%` | The button's width. A narrower button is centred; `fit-content` makes it as wide as its label. |

The text boxes keep the browser's own appearance, so the colour variables do not reach them; a rule for `.field input` does.
Set the page's background with `--background-color`: a `background` on `body` colours only the column the form is in, because the default styles put the page's background on `:root`.

Any other rule of yours also wins over the default styles, however it selects: `input { padding: 1rem; }` is enough to change every text box.
This works because the default styles are in a CSS cascade layer, named `defaults`: a layer is a group of rules that CSS ranks below every rule outside it.
The parts of the pages a rule can select:

| Selector | Part |
|---|---|
| `body[data-page="signup"]`, `body[data-page="signup_confirmation"]` | The page, so one rule can apply to one page only. |
| `header`, `footer` | The blocks from `header` and `footer` in the page text. |
| `main` | Everything between them. |
| `main > h1` | The heading. |
| `.intro`, `.signin`, `.confirmation` | The blocks from `intro`, `signin` and `message` in the page text, or the built-in text in their place. |
| `.alert` | A message above the form, such as "Too many signups have been tried recently." |
| `#signup` | The form: the fields and the button. |
| `.fields` | All the fields, without the button. |
| `.field` | One field: its label, its box, and its error. `.field.invalid` is a field that is wrong, and `[data-field="user_id"]` selects a field by name. |
| `.field-group[data-group="password"]` | The password and its repeat, two fields, together. |
| `.field .hint`, `.field .error` | A field's hint and its error message. The default styles add the parentheses around a hint. |
| `#signup-button`, also `.primary` | The Sign up button. While a signup is sent it has the class `busy`. |
| `#email-in-use` | The dialog shown when the email address already has an account. |

These names, and the variables, stay the same from one release to the next.

#### Replacing the default styles

With `mode: replace` the pages have none of the default styles: no colours, spacing, widths or fonts, no variables, and no parentheses around hints.
A page with an empty stylesheet looks like plain HTML, and your file styles it from there, using the selectors above.
The pages also stop following the browser's dark theme, and are light unless your file sets `color-scheme: light dark` on `:root`.

Two things stay, because the pages need them in order to work:

- While a signup is sent, the button shows a spinner and its busy label in place of its label.
- The dialog for an email address that already has an account is centred over the form, and the page behind it is dimmed.

A rule of yours can still change either, by naming `#signup-button` or `#email-in-use`.

### The pages' icon

A browser shows a site's icon, its favicon, in the tab and beside a bookmark, and the service can serve one of yours:

```yaml
page:
  favicon:
    - file: favicon.ico
      sizes: [16x16, 32x32, 48x48]
```

`file` is the image, and a relative path starts from the config file's folder.
The service serves it at `favicon.ico` beside the pages, whatever the file's name, and both pages link to it there.
The link has no leading slash, so behind a proxy that serves the pages under a path of its own, the icon's address follows the pages.
With the service at the root of a host, the icon is at `/favicon.ico`, which is also where a browser or a bookmark tool looks for an icon without reading a page.

The file is sent as the type its name's ending says, and a browser goes by that type, not by the address, so a PNG or an SVG works as well as an `.ico`.
The endings it takes are `.ico`, `.png`, `.svg`, `.jpg`, `.jpeg`, `.gif`, `.webp` and `.avif`.

`sizes` lists the sizes of the images in the file, which the pages pass on to the browser in the link's `sizes` attribute.
A size is `<width>x<height>` in pixels, such as `32x32`, or `any`, for an image that scales, such as an SVG.
A browser uses the sizes to choose between icons, so with one icon they change nothing it shows, and they can be left out.
The service does not check them against the file.

`page.favicon` is a list so that a later version can serve several icons, such as a small one for tabs and a large one for a phone's home screen.
This version takes one, and a list of more is an error.

The file is read when the service starts and on a reload, so a change to it needs a reload.
A file that is missing, is a directory, or has an ending not listed above is an error, and so is a `page.sources.images` without `self`, because the browser would then refuse the icon; the service prints the error and does not start, and a reload keeps the running config.

### Pending signups and cleanup

Cleanup deletes signups that nobody approved.
"Approved" is whatever you decide makes a user stop being pending, written as a rule about their groups and attributes; approving someone is then an ordinary change in LLDAP that makes the rule false for them.

Cleanup deletes a user only if all three hold:

- the user has a time in the attribute `signup.time_attribute` names;
- that time is older than `cleanup.after`;
- the user matches the pending rule.

Cleanup therefore requires `signup.time_attribute`, and the service refuses to start with cleanup on and no attribute named.
The attribute can be one of two kinds, and the choice decides which accounts cleanup can touch:

- **An attribute of your own**, such as `signup-time`.
  Only this service sets it, on each signup, so cleanup never deletes an account created by hand, or a signup from before the attribute was named.
  `setup-lldap` adds the attribute to LLDAP's schema.
  The time is recorded with or without cleanup, so naming it from the start means that turning cleanup on later also covers earlier signups.
- **`creation_date`**, LLDAP's own record of when a user was created.
  Nothing in LLDAP's schema changes, but every user has one, so the pending rule alone decides: an account created by hand that matches the rule is deleted too.
  A rule such as `in-group:pending` matches only accounts someone put in that group; `no-groups` matches every account without a group.

Whatever the rule, cleanup never deletes a member of one of LLDAP's own groups, `lldap_admin`, `lldap_password_manager` and `lldap_strict_readonly`.
Cleanup runs when `serve` starts and then every hour, or every `cleanup.after` if that is shorter, and logs each user it deletes.

The pending rule is a list of conditions, combined with `all` (every condition is true) or `any` (at least one is):

| Condition | True while the user |
|---|---|
| `in-group:NAME` | is a member of the group NAME |
| `not-in-group:NAME` | is not a member of NAME |
| `no-groups` | is in no groups at all |
| `has:ATTR` | has any value in the attribute ATTR |
| `lacks:ATTR` | has no value in ATTR |
| `has:ATTR=VALUE` | has VALUE in ATTR |
| `lacks:ATTR=VALUE` | does not have VALUE in ATTR |

There is one level of combining, not nested expressions; a rule that seems to need nesting can usually be written by giving signups a group or attribute of their own to check for.

The service refuses to start if a user exactly as a signup creates them would not match the rule, because cleanup could then never delete anyone.
Every group and attribute the rule names must also exist in LLDAP, and `setup-lldap` does not create them: a misspelled group in `not-in-group:` would otherwise match every signup.
`check` reports a missing one, and cleanup checks before every run and deletes nothing until it exists.
Group and attribute names match in any case, as LLDAP matches them.

A pending rule decides only what cleanup deletes.
Keeping pending users out of applications is up to the applications' own checks, usually group membership; with the `authelia` method, keeping them out with Authelia's `users_filter` would stop Authelia finding them to send the email.

### Programs and hooks

A custom command can run at five points: as the password step, and as a hook before and after each signup and each user cleanup deletes.
Each is a list in the config, the program and its arguments, and the service runs it directly, with no shell, so nothing a person types into the form can be read as shell syntax.

The program gets the user on its standard input, as one JSON object:

```json
{
  "event": "signup.pre",
  "user": {
    "id": "alice",
    "email": "alice@example.com",
    "display_name": "Alice",
    "groups": ["pending"],
    "attributes": {"first_name": ["Alice"], "signup-time": ["2026-12-01T12:00:00Z"]}
  },
  "address": "192.0.2.10"
}
```

`event` is `signup.pre`, `signup.password`, `signup.post`, `cleanup.pre` or `cleanup.post`.
In a signup, the user is as the service creates them, and `address` is the address the signup came from, as the limits count it; in a cleanup, the user is as they are in LLDAP, and there is no address.
Attribute names are lower-case, and each has a list of values, as in LLDAP; the photo is left out.

A program succeeds by exiting 0 before its timeout, 30 seconds unless its `timeout` says otherwise; at the timeout it is killed, with any programs it started.
A program keeps running if the person closes the page, so one cannot be stopped halfway through sending an email.
It runs as the service's user, with the service's environment, so it can read a systemd credential the unit gives the service.
What it writes to standard error goes into the log line when it fails.

What a failure does depends on where the program runs:

| Program | If it fails |
|---|---|
| `hooks.signup.pre` | The signup is refused, before anything is created. |
| `password` (method `command`) | The user is deleted, or kept with `on_failure: keep`; see "The password step". |
| `hooks.signup.post` | The failure is logged and the user kept, or the user is deleted with `on_failure: undo`. It runs only after a password step that succeeded. |
| `hooks.cleanup.pre` | The user is not deleted this time; the next cleanup run tries again. |
| `hooks.cleanup.post` | The failure is logged; the user is already deleted. |

The first line the pre hook or the password program writes to standard output is a message for the person signing up: the page shows it in place of its own text, when the pre hook refuses a signup and whenever the password program runs.
A `page.signup_confirmation.message` in the config replaces the password program's line, and shows it only where it has `{{.CommandMessage}}` (see "The pages' text").
It is shown as plain text, without control characters, and cut to 200 characters.
A program that prints nothing leaves the page's own text, such as "Your account could not be created."
What the post hook and the cleanup hooks print is ignored.

## Configuration

The config is one YAML file.
It is read strictly: a key the service does not know is an error naming it, so a misspelled key cannot be silently ignored.
Durations are Go durations, such as `30m` or `168h`; Go has no unit for days.

### Connections

| Key | Default | Meaning |
|---|---|---|
| `listen` | `127.0.0.1:8080` | The address and port the form is served on, over plain HTTP, and HTTPS too with `tls`. A change takes effect on restart. |
| `tls.cert`, `tls.key` | none | The certificate file, with any intermediate certificates after it, such as certbot's `fullchain.pem`, and its private key file, both PEM, for HTTPS. A relative path is relative to the config file's folder. Read at start and on each reload. |
| `tls.serve` | `both` with a certificate, else `http` | `both`: plain HTTP and HTTPS. `https`: HTTPS only, with a plain request redirected to it. `http`: plain HTTP only, even with a certificate. |
| `tls.listen` | `listen` | An address of its own for HTTPS, leaving `listen` to plain HTTP. A change takes effect on restart. |
| `trusted_proxies` | none | Addresses or CIDR prefixes of reverse proxies whose `X-Forwarded-For` the service believes. |
| `lldap.url` | required | LLDAP's web address, which serves its GraphQL API. |
| `lldap.username` | required | An LLDAP user in `lldap_admin`. |
| `lldap.password_file` | required | A file holding that user's password, so the password is not in the config. Read at start and on each reload. |
| `lldap.ldap_url` | required with `form` | LLDAP's LDAP port, where `password.method: form` sets passwords: `ldap://`, such as `ldap://127.0.0.1:3890`, or `ldaps://`, such as `ldaps://lldap.example.com:6360`, where the password crosses a network; see "Form". Not allowed with another method. |

### Password step

Every key here must be one the chosen method uses, so a setting that would do nothing is an error rather than a surprise; see "The password step" for what each method does.

| Key | Default | Meaning |
|---|---|---|
| `password.method` | required | `authelia`, `lldap`, `command`, `form` or `none`. |
| `password.command` | required with `command` | The program to run and its arguments, as a list, such as `[/usr/local/bin/send-welcome, --new]`. |
| `password.timeout` | `30s` | How long the program may run, with `command`. |
| `password.on_failure` | `undo` | `undo` deletes the user if the step fails, so the person can try again; `keep` leaves the user without a way to set a password. Not allowed with `none`, which cannot fail. |
| `authelia.url` | `login_url` without its query, with `authelia` | Authelia's address as people use it, exactly as an `authelia_url` in Authelia's session cookie configuration, port included. Authelia refuses a reset requested at any other address, and every signup then fails with a message saying so. With `authelia`, set it or `login_url`. Not allowed with another method; for a sign-in link, use `login_url`. |
| `login_url` | `authelia.url` with `authelia`, otherwise none | The sign-in page the form links to; see "The sign-in link". Left out with another method, the form shows no link. |

### Limits

| Key | Default | Meaning |
|---|---|---|
| `limits.window` | `1h` | The sliding window the limits count over. |
| `limits.per_address` | `3` | Attempts allowed from one client address in the window. |
| `limits.total` | `20` | Attempts allowed from all addresses together in the window. |

### Page text

Each key sets the text at one place on a page: the keys under `page.signup` on the signup page, and those under `page.signup_confirmation` on the confirmation page; "The pages' text" shows where each place is.
Every key but `browser_title` has a second form ending in `_file`, such as `page.signup.header_file`, whose value is the path of a file of HTML to use in place of text.
A relative path is relative to the config file's folder, the files are read at start and on each reload, and setting both forms for one place is an error.

| Key | Default | Meaning |
|---|---|---|
| `page.signup.browser_title` | `title`, or `Sign up` when the heading is a file | The title in the browser's tab. Text only. |
| `page.signup.title` | `Sign up` | The heading. |
| `page.signup.header` | none | A block above the heading, such as a logo or the site's name. |
| `page.signup.intro` | none | A block between the heading and the first field. |
| `page.signup.button` | `Sign up` | The label of the button that sends the form. |
| `page.signup.button_busy` | `Creating your account...` | The button's label while a signup is being sent. |
| `page.signup.repeat_password` | `Repeat password` | The label of the box that asks for the password again. Not allowed without `password.method: form`. |
| `page.signup.signin` | "Already have an account? Sign in.", with a link | The line below the form that points to `login_url`. As text it has no link; for one, use `signin_file`. Not allowed without `login_url`. |
| `page.signup.footer` | none | A block below everything, such as terms or a contact. |
| `page.signup_confirmation.browser_title` | `title`, or `Account created` when the heading is a file | The title in the browser's tab. Text only. |
| `page.signup_confirmation.title` | `Account created` | The heading. |
| `page.signup_confirmation.header` | none | A block above the heading. |
| `page.signup_confirmation.message` | a message for the password method | The page's message to the new user. |
| `page.signup_confirmation.footer` | none | A block below everything. |

### Page assets

A directory of files the service serves beside the pages; see "Files beside the pages".

| Key | Default | Meaning |
|---|---|---|
| `page.assets.directory` | none | The directory of files to serve. Relative to the config file's folder. Without it the service serves no files. |
| `page.assets.url_path` | `/assets` | The path the files are served under. `public`, `public/` and `/public/` all mean `/public`. It cannot be `/health`. Not allowed without `directory`. |

### Page stylesheet

A file of CSS for both pages; see "Styling the pages".

| Key | Default | Meaning |
|---|---|---|
| `page.stylesheet.file` | none | The file of CSS. Relative to the config file's folder. Read at start and on a reload. |
| `page.stylesheet.mode` | `merge` | `merge` adds the file to the default styles, and its rules win; `replace` leaves the default styles out. Not allowed without `file`. |

### Page icon

The icon both pages link to; see "The pages' icon".

| Key | Default | Meaning |
|---|---|---|
| `page.favicon` | none | A list of icons. This version takes one. Needs `self` in `page.sources.images`. |

Each entry of `page.favicon` is one icon:

| Key | Default | Meaning |
|---|---|---|
| `file` | required | The image, served at `favicon.ico` beside the pages. Relative to the config file's folder. Read at start and on a reload. It ends in `.ico`, `.png`, `.svg`, `.jpg`, `.jpeg`, `.gif`, `.webp` or `.avif`. |
| `sizes` | none | The sizes of the images in the file, for the link's `sizes` attribute: each `<width>x<height>` in pixels, or `any`. Not checked against the file. |

### Page sources

Where the pages may load images, fonts and stylesheets from; see "Images, fonts and stylesheets".
Each key is a list of sources: `self`, an origin such as `https://cdn.example.com`, or `data`.

| Key | Default | Meaning |
|---|---|---|
| `page.sources.images` | `[self]` | Sources of images. |
| `page.sources.fonts` | `[self]` | Sources of fonts. |
| `page.sources.stylesheets` | `[self]` | Sources of linked stylesheets. `data` is not allowed, and the pages' own inline styles need no entry. |

### Signup

LLDAP accepts only letters, digits and dashes in the name of an attribute it creates, so the names in `signup.time_attribute`, `signup.attributes` and the fields of `signup.form` must follow that rule, and the service refuses to start if one does not; LLDAP's own attributes, such as `first_name`, are the exception.

| Key | Default | Meaning |
|---|---|---|
| `signup.time_attribute` | none | The user attribute cleanup counts age from, which cleanup requires: an attribute of your own, such as `signup-time`, which each signup records its time in and `setup-lldap` creates as a date and time, or `creation_date`, which LLDAP sets on every user and needs no schema change. Left out, no time is recorded. See "Pending signups and cleanup" for what the choice means. |
| `signup.groups` | none | Groups each signup joins. |
| `signup.attributes` | none | Attributes each signup gets, as `name: value`. `setup-lldap` creates missing ones as text, hidden from users and not editable by them; create one yourself in LLDAP first if it should be another type. |
| `signup.form` | the default form | The form's fields, in page order; see below. |

Each entry of `signup.form` is one field:

| Key | Default | Meaning |
|---|---|---|
| `field` | required | The LLDAP user attribute the field fills, by LLDAP's name, in any case. `user_id`, `mail`, `display_name`, `first_name`, `last_name` and `avatar` are handled as "A signup" describes; any other is a line of text, and `setup-lldap` creates it as text if LLDAP lacks it. Attributes LLDAP sets itself, `uuid`, `creation_date`, `modified_date` and `password_modified_date`, are refused, as are `username` and `email`, which are `user_id` and `mail` in LLDAP. `password`, allowed only with `password.method: form`, is the password, shown as a box for it and one to repeat it. |
| `label` | the field's usual label, or the attribute's name | The field's name on the form. |
| `hint` | the field's usual hint, if it has one | Shown beside the label, in parentheses the page adds. An optional field with no hint shows "optional". |
| `required` | `false`, except for `user_id`, `mail` and `password` | Whether a blank value is an error on the form. |

`user_id` and `mail` must both be listed, since their place in the list is their place on the page, and neither can be optional.
With `password.method: form`, so must `password`, and the default form then ends with it.
The default, written out:

```yaml
signup:
  form:
    - field: user_id
    - field: display_name
    - field: mail
    - field: first_name
      required: true
    - field: last_name
```

A form with a photo and an attribute of your own, and no first or last name:

```yaml
signup:
  form:
    - field: user_id
      label: Login name
    - field: mail
    - field: display_name
    - field: nickname
      label: Nickname
      hint: What friends call you
    - field: avatar
      label: Photo of you
```

An attribute has one source, so the service refuses to start if a field fills an attribute that `signup.attributes` or `signup.time_attribute` also sets.
With cleanup on, a field for an attribute the pending rule tests is a config error too, since a person could then approve their own signup by what they type.

### Cleanup

| Key | Default | Meaning |
|---|---|---|
| `cleanup.after` | off | How long a signup may stay pending before it is deleted. Leave it out, or set `0` or `-1`, for no cleanup. |
| `cleanup.pending.match` | `all` | `all` or `any`: how the conditions combine. |
| `cleanup.pending.if` | required with cleanup on | The conditions; see "Pending signups and cleanup". |

The service refuses to start if `cleanup.after` is set without `signup.time_attribute`, since cleanup counts age from it, or without conditions, since every signup older than it would then be deleted whether approved or not.

With cleanup off, `cleanup.pending` may stay in the config and is ignored, so `cleanup.after` alone turns cleanup on and off.
Only its syntax is checked then, so a misspelled condition is still an error, and nothing it names needs to exist in LLDAP.
The same holds for `hooks.cleanup`.

### Hooks

Each hook is optional, and each has the same keys; see "Programs and hooks" for when it runs and what its failure does.

| Key | Default | Meaning |
|---|---|---|
| `hooks.signup.pre`, `hooks.signup.post`, `hooks.cleanup.pre`, `hooks.cleanup.post` | none | A hook, with the keys below. |
| `command` | required | The program to run and its arguments, as a list. |
| `timeout` | `30s` | How long it may run before it is killed. |
| `on_failure` | `keep` | Only on `hooks.signup.post`: `keep` leaves the user if the hook fails, and `undo` deletes it. A pre hook's failure always stops what it comes before, and a cleanup post hook runs after the user is gone, so neither takes it. |

Refusing signups from addresses you have blocked, and telling an admin about each signup:

```yaml
hooks:
  signup:
    pre:
      command: [/usr/local/bin/check-blocklist]
    post:
      command: [/usr/local/bin/notify-admins, --signup]
      timeout: 10s
```

### Examples

Signups record when they signed up, and nothing is deleted:

```yaml
signup:
  time_attribute: signup-time
```

Signups go into `pending`, and are deleted after a week unless an admin moves them out of it:

```yaml
signup:
  time_attribute: signup-time
  groups: [pending]
cleanup:
  after: 168h
  pending:
    if: [in-group:pending]
```

The same, with no change to LLDAP's schema, counting age from the date LLDAP records; any account left in `pending` for a week is deleted, whoever created it:

```yaml
signup:
  time_attribute: creation_date
  groups: [pending]
cleanup:
  after: 168h
  pending:
    if: [in-group:pending]
```

Signups get no groups, and are deleted after a week unless given one:

```yaml
signup:
  time_attribute: signup-time
cleanup:
  after: 168h
  pending:
    if: [no-groups]
```

Signups join `members` at once, but stay pending until an admin sets `approved` to `yes`:

```yaml
signup:
  time_attribute: signup-time
  groups: [members]
  attributes:
    approved: "no"
cleanup:
  after: 168h
  pending:
    if: [lacks:approved=yes]
```

Deleted after a week if still in `pending`, or if never given `members`:

```yaml
signup:
  time_attribute: signup-time
  groups: [pending]
cleanup:
  after: 168h
  pending:
    match: any
    if: [in-group:pending, not-in-group:members]
```

`config.example.yaml` is a working starting point with every key, each optional one commented out at its default, and a cleanup section to uncomment.

## Running it

Each release has static binaries for Linux, macOS and Windows on the GitHub release page, and an image for linux/amd64 and linux/arm64 at `ghcr.io/madreasonable/lldap-self-service`.
`lldap-self-service version` prints a binary's version.

To build a static binary yourself:

```console
$ CGO_ENABLED=0 go build -trimpath -o lldap-self-service ./cmd/lldap-self-service
```

### Docker

The image reads its config from `/config/config.yaml`, so mount a folder holding it and the password file at `/config`.
Set `listen: 0.0.0.0:8080` in the config, since the default, `127.0.0.1:8080`, is reachable only from inside the container:

```console
$ docker run -d -v /etc/lldap-self-service:/config:ro -p 8080:8080 ghcr.io/madreasonable/lldap-self-service
```

The image's health check runs `lldap-self-service health`, which asks the service's own `/health` at its `listen` address; it says the service is up, not that LLDAP answers.
The image is a static binary on distroless, which has no shell, so a custom command run inside it must be a static binary too; a command written as a shell script needs an image of your own built on this one, or the binary run outside a container.

### systemd

A systemd unit that keeps the password in a systemd credential, so only the service can read it:

```ini
[Unit]
Description=lldap-self-service
After=network-online.target lldap.service
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/lldap-self-service serve -config /etc/lldap-self-service/config.yaml
ExecReload=/bin/kill -HUP $MAINPID
LoadCredential=lldap-password:/etc/lldap-self-service/lldap-password
DynamicUser=yes
Restart=on-failure
RestartSec=10

[Install]
WantedBy=multi-user.target
```

with `password_file: /run/credentials/lldap-self-service.service/lldap-password` in the config.
`serve` starts whether or not LLDAP, or Authelia, answers, so the unit needs no ordering after them; `Restart=on-failure` restarts it if it exits on an error, such as its port being taken.

### Serving HTTPS

The service can serve HTTPS itself, from a certificate and key the config names, so it needs no proxy in front for TLS:

```yaml
listen: 0.0.0.0:8443
tls:
  cert: tls/fullchain.pem # relative to the config file's folder
  key: tls/privkey.pem
```

That port answers plain HTTP and HTTPS alike: every TLS connection starts with a byte no HTTP request starts with, and the service hands each connection to the right server by it.
HTTPS is served with HTTP/2, and plain HTTP with HTTP/1.1.
`serve: https` turns plain HTTP into a `308` redirect to the same URL under `https://`, which keeps a signup's `POST` a `POST`.
`tls.listen` puts HTTPS on an address of its own, leaving `listen` to plain HTTP; that address redirects a plain request to itself.

The certificate can come from anywhere that writes the two files: certbot, acme.sh, mkcert or a private CA.
A reload reads them again, but a renewal tool doesn't reload the service by itself, so give it a deploy hook that does, such as `systemctl reload lldap-self-service`.
A file that can't be read, or a key that isn't the certificate's, stops `serve` from starting, fails a reload, which keeps the running config, and is an error in `check`.

### Reloading the config

`serve` reloads its config on `SIGHUP`, from the same file it started with, and reads the LLDAP password file and the certificate again.
The new config is loaded in full first, and replaces the running one only if it loads; otherwise the running config stays, and the log says why.
Everything changes on a reload but `listen` and `tls.listen`, which are bound when `serve` starts: a change to either is logged and waits for a restart.
Requests in flight finish on the config that took them, the limits keep their counts unless the limits changed, and cleanup restarts on the new config.

### Behind a reverse proxy

Behind nginx:

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
}
```

### Logs

Each signup, refusal and cleanup deletion is one log line on standard error, with `outcome=` saying what happened: `created`, `invalid`, `taken`, `email-in-use`, `limited`, `refused`, `reset-limited`, `kept` or `failed` for a signup, and `deleted`, `spared`, `skipped` or `failed` for cleanup.
A line with `err=` says why, including what a failed program wrote to standard error.

## Live tests

The unit tests run against fakes of LLDAP and Authelia; the live tests run the same code against real ones, so a difference between the fakes and the real services shows up as a failing test.
They are the package `internal/livetest`, and are skipped unless you give them a target, so `go test ./...` never reaches a real service.

With Docker, `-live.docker` starts a throwaway LLDAP, Authelia and Mailpit from `test-env/compose.yaml`, and removes them when the tests end:

```console
$ go test ./internal/livetest -live.docker
ok  	github.com/MadReasonable/lldap-self-service/internal/livetest	70.3s
```

Mailpit receives the mail Authelia and LLDAP send, so these tests follow a signup to the end: they read Authelia's email, use its link to set a password, and sign in with it.
The stack's LLDAP serves LDAP and LDAPS too, so the tests set a password typed on the form over each, and sign in with it.
For LLDAP's email they go as far as its link, which LLDAP accepts for the new user; choosing the password on LLDAP's page is not covered.
Most of the time is spent waiting for the containers' health checks.

`-live.config` runs the tests against the LLDAP and Authelia that a service config names, such as your deployment's, which checks that config and its LLDAP account:

```console
$ go test ./internal/livetest -live.config=/etc/lldap-self-service/config.yaml
```

Against a real directory, the tests create only users and groups whose names start with `-live.prefix`, `test-self-service-` by default, and delete them when they end, along with anything an earlier run left.
Cleanup is shown only those users, so it never deletes a real signup, and the tests never change LLDAP's attribute schema there.
They send no email unless you give `-live.email`, a pattern with `{id}` in it: then one signup per run runs the config's password step, so with `authelia` or `lldap` an email arrives for you to see.
Without a wildcard domain, a subaddress works with most mail providers, including Gmail, Outlook.com, iCloud, Fastmail and Proton:

```console
$ go test ./internal/livetest -live.config=/etc/lldap-self-service/config.yaml -live.email='you+{id}@gmail.com'
```

| Flag | Default | Meaning |
|---|---|---|
| `-live.docker` | off | Run against a throwaway LLDAP, Authelia and Mailpit in Docker. |
| `-live.config` | none | Run against the LLDAP and Authelia this service config names. |
| `-live.prefix` | `test-self-service-` | What every test user and group starts with; must end in `-`. |
| `-live.email` | none | An address pattern with `{id}`; set, one signup per run runs the config's password step, which may send a real email. Unset, addresses are `{id}@example.invalid`, which never receives mail. |

The Docker stack's images are pinned in `test-env/compose.yaml`; set `LIVE_LLDAP_IMAGE`, `LIVE_AUTHELIA_IMAGE` or `LIVE_MAILPIT_IMAGE` to run against another version before upgrading to it.
