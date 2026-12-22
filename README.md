# Laboratory Information Management System

Follows samples through a quality control laboratory: registration, tests, results calculated from the readings, a check by a second person, investigations of bad results, and the certificate.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by an automated run through its pages, forms and API with test data, plus unit tests of the calculations. It has not been used in production, and labels were not tested on a real label printer or scanner. Validate your own methods and formulas before you rely on a result.

## Features

- **Samples** with number, barcode label, lot, sampling point, due time, storage place, retention and disposal.
- **Specifications** per product, in revisions. Someone who did not write a revision releases it. A registered sample keeps its limits.
- **Methods** with your own readings and formula, repeated determinations, largest difference, decimals and limit of quantification.
- **Results** are calculated from the readings and kept with them. Nothing is overwritten: a mistake is voided with a reason and stays visible.
- **Blocked by rule:** expired calibration, expired reagent, or no passed control on the instrument.
- **Second person** checks every result before it can be reported.
- **Out of specification:** each such result opens an investigation. The number of retests is fixed in advance, another analyst does them, and a retest that fails as well confirms the result.
- **Control charts** with five control rules for each instrument, and trends by product with Ppk.
- **Certificate** of analysis for printing, with revisions when a sample is reopened.
- **Worklist** sorted by urgency and due time, **CSV import** from instruments, CSV export, reports on turnaround and failures, and a JSON API.

## How it works

1. A laboratory manager enters methods, instruments, reagents and products, and writes the specification. Another manager releases it.
2. A sample is registered on the page or by another system. It is received, labelled and appears on the worklist.
3. The analyst enters the readings, or imports them. The program calculates, rounds and compares.
4. A colleague compares the readings with the raw data and accepts the result.
5. A laboratory manager reports the sample. The verdict follows from the results and cannot be chosen.

## Rules and formulas

- Value of a determination = formula of the method. Example for loss on drying: `(m1-m2)/(m1-m0)*100`. Formulas know `+ - * / ^`, brackets, `sqrt`, `ln`, `log` (base 10) and `abs`.
- Result = mean of the determinations, rounded half away from zero to the decimals of the method. The **rounded** value is compared with the limits, and a value equal to a limit conforms.
- Difference = (largest − smallest) ÷ mean × 100. If it is larger than the method allows, the result is saved as void and the test is repeated.
- Below the limit of quantification the result is printed as `< limit`. It meets an upper limit, and never a lower limit above zero. A specification cannot have an upper limit that the method cannot measure.
- Due = receipt + longest turnaround of the tests. Urgent samples are due after the hours in the settings if that is earlier. Nights and weekends count.
- Laboratory error in an investigation voids the first result. The last retest counts, or the test starts again if none was ordered. Nobody investigates or checks a result of their own.
- Verdict: does not conform if one result fails; incomplete if a test of the specification was left out; otherwise conforms.
- Control: z = (value − target) ÷ standard deviation. A run is rejected by 1-3s, 2-2s, R-4s, 4-1s or 10x. The instrument is blocked for the method until the cause is recorded and a new run passes.
- Ppk = distance from the mean to the nearer limit ÷ (3 × standard deviation, n − 1).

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

Needs Go 1.24 or later and nothing else.

    go run .

Open http://127.0.0.1:8053 and enter the setup code printed in the terminal. Add at least two laboratory managers and two analysts, because nobody checks their own work.

| Variable | Default | Meaning |
|---|---|---|
| `ADDR` | `127.0.0.1:8053` | listen address |
| `DATA_DIR` | `data` | data folder; one running copy per folder |
| `TLS_CERT`, `TLS_KEY` | – | serve HTTPS |
| `COOKIE_SECURE` | – | set to `true` behind an HTTPS proxy |

## Import from instruments

A CSV file in UTF-8. The first line names the columns: `sample`, `method`, `instrument`, `reagent` (lot), and one column for each reading, or `value`.

    sample,method,instrument,reagent,m0,m1,m2
    S000012,LOD,BAL-1,,25.1034,27.1050,27.0231
    S000012,LOD,BAL-1,,24.9871,26.9903,26.9079

Lines with the same sample and method are determinations of one result. One wrong line stops the whole import. Semicolons are accepted, then with a decimal comma. Imported results pass the same rules as typed ones.

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Overview | `/dashboard` | Viewer |
| Samples | `/samples` | Viewer |
| Worklist | `/worklist` | Viewer |
| Out of specification | `/investigations` | Viewer |
| Control charts | `/controls` | Viewer |
| Trends | `/trends` | Viewer |
| Products | `/products` | Viewer |
| Methods | `/methods` | Viewer |
| Instruments and reagents | `/equipment` | Viewer |
| Reports | `/reports` | Viewer |
| Settings | `/settings` | Laboratory manager |
| Users | `/admin/users` | Administrator |
| API tokens | `/admin/tokens` | Administrator |
| Audit trail | `/admin/audit` | Administrator |
| Download backup | `/admin/backup` | Administrator |
| Public start page | `/` | none |
| Health check | `/healthz` | none |
<!-- /pages -->

## Roles

| Role | Can do |
|---|---|
| Viewer | see samples, results, certificates and reports |
| Analyst | also register and receive samples, enter, import and check results, run controls, reagents |
| Laboratory manager | also methods, products, specifications, instruments, investigations, reports of samples, settings |
| Administrator | also users, API tokens, audit trail, backup |

## API

Create a token under API tokens.

    TOKEN=...
    BASE=http://127.0.0.1:8053/api/v1

    # register a sample; it is received in the laboratory later
    curl -X POST $BASE/samples -H "Authorization: Bearer $TOKEN" \
      -d '{"product":"POW","type":"Finished product","lot":"L240","point":"Drum 1","urgent":false}'

    # readings from an instrument
    curl -X POST $BASE/samples/S000012/results -H "Authorization: Bearer $TOKEN" \
      -d '{"method":"LOD","instrument":"BAL-1","determinations":[{"m0":25.1034,"m1":27.1050,"m2":27.0231},{"m0":24.9871,"m1":26.9903,"m2":26.9079}]}'

    # does every sample of a lot conform?
    curl $BASE/products/POW/lots/L240 -H "Authorization: Bearer $TOKEN"

    # control measurement
    curl -X POST $BASE/controls/C7/runs -H "Authorization: Bearer $TOKEN" -d '{"instrument":"PH-1","value":7.02}'

The API gives out a result only after the check by a second person. A lot conforms only if each of its samples that was not cancelled is reported and conforms.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| POST | `/api/v1/samples` | Analyst |
| GET | `/api/v1/samples/{number}` | Viewer |
| POST | `/api/v1/samples/{number}/results` | Analyst |
| GET | `/api/v1/worklist` | Viewer |
| GET | `/api/v1/products/{code}/lots/{lot}` | Viewer |
| POST | `/api/v1/controls/{code}/runs` | Analyst |
<!-- /endpoints -->

## Limits

- No direct connection to instruments (serial, OPC UA, chromatography software). They deliver a CSV file or call the API.
- Not accredited or validated for you. Good laboratory practice, ISO/IEC 17025 or rules for medicines ask for more than software, and also for proof that this software works in your laboratory.
- Checks and releases are entries with the name of the signed-in user, not electronic signatures under a regulation such as 21 CFR Part 11.
- No measurement uncertainty, no calibration curves, no stability programme with planned dates, no microbiology plate counts.
- A limit is a range or a described appearance. Rules that need several samples together, such as an average over ten tablets, are not included.
- The control rules look at one control material at a time.
- No attachments, no email messages and no invoices.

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
