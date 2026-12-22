# Product Sampling Campaign App

Records who received product samples and what they think of them. It is made for brand teams that give samples
away at stations, markets, shops and events, and want to know afterwards where the samples went, what people said
and what it cost.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by an automated run
through its pages, forms and API with test data, and by unit tests of the stock, the results and the erasing of
personal data. It has not been used in production: test it with your own data first.

## Features

- **Stock by lot**: received, sent to a site, given away, returned, waste, missing. A site is closed with a count,
  and missing samples need an explanation.
- **Blocked and expired lots cannot be handed out.** When a lot is blocked, every site sees it at once. The page
  of the lot lists the sites and the people who received it, for a warning.
- **Giving samples away** from a phone: count them, write down the code of a card, or record a person.
- **Consent first.** A person is recorded only after agreeing to your text. Each version of the text is kept, and
  the record shows which one the person agreed to.
- **A limit per person**, recognised by e-mail address or phone number, and an age check where you ask for one.
- **Answers through the code on the card**, on a page without account or app. Ratings, recommendation from 0 to 10,
  yes or no, choices and own words. Each card answers once.
- **An open code** for posters. Its answers are counted apart, because one person can answer several times.
- **Personal data ends.** People delete their data themselves with their code, managers erase one person or all
  whose time is over. Erased data is also removed from the database files; the counts of the campaign stay.
- **Results** for each site and campaign: response rate, buyers, lost samples, cost per sample and per buyer.
- Reminder list of people who agreed to be contacted and have not answered. CSV export of sites, answers and cards.

<!-- included -->
## Included in the application

- Setup page that creates the first administrator with a one-time code from the console
- Users with four roles, password change and an administrator page to manage them
- API tokens with their own role, which can be revoked at any time
- Audit trail of changes, with who, when and what
- Download of a backup of all records from the browser
- Pages that adapt to phones, tablets and wide screens, and a print layout
- One program file with all pages inside: no database server, no Node.js, no Docker, no third-party packages
<!-- /included -->

## Run

Needs Go 1.24 or later. There are no other dependencies.

    go run .

Open http://127.0.0.1:8133. On the first start, the console prints a setup code for creating the
administrator.

| Variable | Default | Purpose |
| --- | --- | --- |
| `ADDR` | `127.0.0.1:8133` | Address to listen on. Use `0.0.0.0:8133` to reach it from other computers |
| `DATA_DIR` | `data` | Folder for the database. Back it up, or use "Download backup" |
| `TLS_CERT`, `TLS_KEY` | empty | Certificate files for HTTPS |
| `COOKIE_SECURE` | empty | Set to `true` behind an HTTPS proxy |

People answer at `/r`, for example `https://samples.example.com/r?code=ABCD2345`. They can do that only when the
server can be reached from the internet, with HTTPS.

## Set up

1. Under Data protection, enter who is responsible, a contact, the text people agree to, and how long you keep the
   data. Have the text and the time checked for your country.
2. Add the product with its cost per sample and what staff must tell people, and receive the first lot.
3. Add a campaign with its questions and sites. Enter the user name of the promoter as staff.
4. Start the campaign, make a list of codes for the printer, and send samples to the sites.
5. After each day, count what is left and close the site. Close the campaign when the last answers are in.

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Dashboard | `/dashboard` | Viewer |
| My sites | `/my` | Promoter |
| Campaigns | `/campaigns` | Viewer |
| Stock | `/lots` | Viewer |
| People | `/people` | Campaign manager |
| Products | `/products` | Viewer |
| Data protection | `/settings` | Viewer |
| Users | `/admin/users` | Administrator |
| API tokens | `/admin/tokens` | Administrator |
| Audit trail | `/admin/audit` | Administrator |
| Download backup | `/admin/backup` | Administrator |
| Public start page | `/` | none |
| Health check | `/healthz` | none |
<!-- /pages -->

## Roles

| Role | Can do |
| --- | --- |
| Viewer | See and export results, sites and stock, without personal data |
| Promoter | Also send samples to a site, hand them out, close the site and block a lot |
| Campaign manager | Also plan campaigns, receive and release lots, and see, correct, export and erase people |
| Administrator | Also manage users and API tokens, see the audit trail and download backups |

Promoters enter people but cannot look them up. The audit trail names people only by number.

## API

Create a token under API tokens and send it as `Authorization: Bearer TOKEN`.

    curl -X POST http://127.0.0.1:8133/api/v1/handouts -H "Authorization: Bearer TOKEN" \
      -d '{"site":1,"lot":"L-100","quantity":1,"code":"ABCD2345"}'

    curl -X POST http://127.0.0.1:8133/api/v1/responses -H "Authorization: Bearer TOKEN" \
      -d '{"code":"ABCD2345","answers":{"1":"5","2":"9"},"buying":"plans"}'

    curl http://127.0.0.1:8133/api/v1/campaigns/1/results -H "Authorization: Bearer TOKEN"

A handout can carry a `person` with `name`, `email`, `phone`, `may_be_contacted` and `agreed`; without `agreed` it is
refused. Campaigns with a lowest age need `age_checked`. `answers` uses the numbers of the questions, `buying` is
`bought`, `plans` or `no`.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| POST | `/api/v1/handouts` | Promoter |
| POST | `/api/v1/responses` | Promoter |
| GET | `/api/v1/campaigns/{id}/results` | Viewer |
<!-- /endpoints -->

## How the numbers are worked out

- **Lost** = waste + missing at the count. Lost in percent = lost ÷ (given away + lost) × 100.
- **Cost** = (given away + lost) × cost per sample + costs of the sites + costs of the campaign. Returned samples
  cost nothing.
- **Cost per sample** = cost ÷ samples given away. Cost per buyer = cost ÷ people with a card who said that they have
  bought the product.
- **Response rate** = answers with a card ÷ cards handed out × 100. Samples that were only counted and answers with
  the open code are not part of it.
- **Recommendation score** = share of 9 and 10 − share of 0 to 6, from cards and the open code.
- **Erase on** = the day the last campaign of the person was closed + the days under Data protection. The
  application shows who is due; a manager confirms the erasing.

The calculation is in `internal/domain/results.go`, with a worked example in `domain_test.go`.

## Limits

- It does not make you compliant with data protection, food or advertising law. The texts, the time for keeping
  data, age limits and what may be given away depend on your country: ask an expert.
- The phone or tablet at the site needs a connection. There is no offline mode.
- No e-mails or text messages are sent. Export the reminder list and use your own tool.
- Codes are typed. To print QR codes, give the addresses in the card list to your printer.
- Buying is what people say, not what tills record, and people who answer are often not like those who do not.
- Backups that you downloaded before still contain erased people. Delete old backups as part of your routine.
- One product per campaign.

<!-- zenvosoft -->
## Data and security

- Data is stored in the data folder. Every change is written to disk before it is confirmed, and replayed after a crash.
- Passwords are stored as salted PBKDF2-SHA256 hashes with 600,000 rounds. API tokens are stored as hashes only.
- Sign-in is blocked for a few minutes after repeated wrong passwords, and sessions end after 12 hours.
- Forms are protected against cross-site requests, and pages are sent with a content security policy.
- The server listens on this computer only until you change `ADDR`. Turn on HTTPS before you use it over a network.
- To restore the records, save the backup as `snapshot.json` in an empty data folder and start the application. Files that the application keeps outside its records, where it has any, must be copied separately.

## Project layout

    main.go                 settings and start
    internal/domain/        records, business rules and calculations
    internal/handlers/      pages, forms, CSV exports and JSON API
    internal/platform/      storage, sign-in, audit trail and web server
    ui/templates/           HTML pages
    ui/static/              styles

Build one program file with `go build -trimpath -o bin/ .`

## About Zenvosoft

[Zenvosoft](https://www.zenvosoft.com) provides engineering and technology services for small and medium
businesses, with 20+ years of experience in software, automation and IT projects. We start with the work
your team does today, agree on a measurable result, and hand over code and documentation your team can maintain.

**What we do**

- [AI engineering](https://www.zenvosoft.com/services/ai-solutions)
- [Factory automation](https://www.zenvosoft.com/services/factory-automation)
- [Custom software](https://www.zenvosoft.com/services/custom-software-development)
- [Business automation](https://www.zenvosoft.com/services/business-process-automation)
- [Cloud and DevOps](https://www.zenvosoft.com/services/cloud-devops)
- [Data and analytics](https://www.zenvosoft.com/services/data-engineering-analytics)
- [Managed IT and security](https://www.zenvosoft.com/services/managed-it-cybersecurity)
- [Digital platforms](https://www.zenvosoft.com/services/commerce-digital-platforms)
- [SEO, technical SEO and AEO](https://www.zenvosoft.com/services/seo-technical-seo-aeo)

## Contact

Do you want this application adapted to your site, connected to your machines or ERP, or installed for you?

- Contact page: https://www.zenvosoft.com/contact
- Email: [hello@zenvosoft.com](mailto:hello@zenvosoft.com)
- Website: https://www.zenvosoft.com

## Contributors

Designed, written and maintained by **Zenvosoft**.

Copyright 2026 Zenvosoft.
<!-- /zenvosoft -->
