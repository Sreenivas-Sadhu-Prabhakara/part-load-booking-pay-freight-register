# Part-Load Booking & To-Pay Freight Register

A free, offline, single-binary register for part-load (LTL) booking offices and
parcel booking agents in India. Book each consignment paid or to-pay, build the
truck loading sheet (trip challan) that consolidates them, count the goods in at
the destination branch, record delivery and to-pay collection there, and read a
branch-wise booking register and an outstanding-to-pay register.

Part of **[Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/)**,
free open-source tools for micro and small businesses.

## What it does

- **Books consignments**: booking branch, destination branch, consignor,
  consignee, goods, packing, articles, weight (to the gram), freight (in whole
  paise) as *paid at booking* or *to pay at destination*, optional LR/bilty
  number and declared value. Booking numbers (`PUN/0001`) are allocated per
  branch by the tool and cannot be typed.
- **Builds the loading sheet** for a trip (`PUN/T0001`: vehicle, driver, route).
  Only consignments in the booking godown for the same route can be loaded; a
  consignment can be on one open trip only. Dispatch fixes which consignments
  are on the sheet; a booking corrected after dispatch shows its corrected
  particulars there, marked with what the sheet read when the truck left. The sheet
  totals articles, weight, to-pay freight to collect at the destination and paid
  freight, and prints.
- **Arrival**: the destination branch counts each consignment's articles off the
  truck. Shortfalls are named on the sheet, the consignment and both registers.
- **Delivery and to-pay collection**: collections can never exceed what is due.
  A delivery while freight is still owed is refused unless *release on credit*
  is ticked with a written reason; such a consignment stays outstanding, listed
  first.
- **Outstanding-to-pay register**, by destination branch, split into
  *delivered, still owed* / *in the destination godown* / *not yet arrived*,
  with days waiting, and a separate list of consignments where more was
  collected than is now due (after a downward correction). It always says how
  many to-pay consignments it checked, so an empty list is evidence, not silence.
- **Branch-wise booking register** for a period: bookings, articles, weight, paid
  freight taken at the counter, to-pay freight raised, to-pay freight collected
  at the branch as destination, and what is due there today. Cancelled bookings
  are listed and kept out of the totals.
- **CSV export** of both registers.

### How the book is kept

Every action is one entry in an **append-only log**: no edit path, no delete
path. A correction is a new entry that supersedes the booking's particulars, is
marked wherever the booking appears, and keeps the original visible. A
cancellation keeps the number. Every total is derived by replaying the log; none
is stored. Each entry records two dates: the event date the person gives, and
the time this tool recorded it.

Each entry is hashed with SHA-256 over the previous entry's hash and its own
canonical JSON, tagged `plbr-entry-v1`. The tool re-walks the chain on every
page load and names the first entry that was changed, removed or reordered. While
the chain is broken, or the log fails to replay under the rules, the tool
refuses new entries and CSV exports and shows a red banner. This detects edits to
the file. It cannot stop someone who can write the file from replacing the whole
book with another self-consistent one, so keep a backup elsewhere.

## Who it's for

Part-load / LTL booking offices and parcel booking agents moving goods godown to
godown between their own branches.

## The rules it implements

| Rule | Source | What this tool does with it |
| --- | --- | --- |
| Consignor executes a goods forwarding note declaring the value and whether the goods are dangerous | [Carriage by Road Act, 2007, s. 8](https://www.advocatekhoj.com/library/bareacts/carriagebyroadact/8.php) (read 29 Dec 2026) | Records the declared value if given. Does not produce the note. |
| Carrier issues a goods receipt in triplicate; it is prima facie evidence of weight and number of packages | [Carriage by Road Act, 2007, s. 9](https://www.advocatekhoj.com/library/bareacts/carriagebyroadact/9.php) (read 29 Dec 2026) | Keeps the LR/bilty number against the booking. Does not print the receipt: see [Digital Consignment Note (Bilty/LR)](https://sreenivas-sadhu-prabhakara.github.io/digital-consignment-note-bilty-lr/). |
| Carrier's liability for loss or damage is limited to a prescribed amount, having regard to value, freight and nature of goods | [Carriage by Road Act, 2007, s. 10](https://www.advocatekhoj.com/library/bareacts/carriagebyroadact/10.php) (read 29 Dec 2026) | Not computed. The prescribed amount (Carriage by Road Rules, 2011) was **not checked** for this build: check current rules. |

The trade practice the tool follows (paid vs to-pay, loading sheet, counting in,
collection at the destination) is convention, not statute. **The loading sheet,
both registers and the CSV layouts are this tool's own working layouts**, not
forms prescribed under the Act or its rules. The CSV layouts live in one file,
`internal/register/csv.go`; the screen and print layouts in `web/assets/app.js`.

Typed amounts accept commas only as well-formed thousands separators (Indian
`1,00,000` or international `100,000`); `1,5`, `1,00,00` or `80,50` are refused
with a message, and extra decimal places are refused, never rounded.

## Install and run

```sh
git clone https://github.com/sreenivas-sadhu-prabhakara/part-load-booking-pay-freight-register.git
cd part-load-booking-pay-freight-register
go build -o part-load-register .
./part-load-register                      # open http://127.0.0.1:8080
./part-load-register -addr 127.0.0.1:9000 -data /path/to/book.json
```

Go 1.25+, standard library only. Tests: `go test ./...`.

## Where data is stored and who can read it

One JSON file, `./part-load-booking-pay-freight-register-data.json` unless `-data`
says otherwise. It holds party names, goods, amounts and the receiver names typed
at delivery. It is written with mode `0600`: readable by your own user account
and by anyone with administrator access to this computer, nobody else. It is
rewritten through a temporary file and a rename, so a crash leaves the old book
intact. An empty, cut-off or unreadable file is refused at start-up, never opened
as a new book. Nothing leaves the machine; the tool makes no outbound network
call. Exported file names carry no party names.

## Scope and accuracy

- **One book, one computer.** The tool binds to 127.0.0.1. A branch on another
  computer cannot record into it and nothing syncs between machines: arrivals,
  deliveries and collections at a far branch must be entered by whoever keeps the
  book, from that branch's slips.
- A consignment travels whole on one truck. Splitting a booking across trucks,
  transhipment through a third branch and "to be billed" (TBB) freight are not
  handled.
- Freight is one amount per booking, typed by the operator; the tool does not
  rate by weight, add hamali or other charges, or work out GST.
- A deduction agreed with a consignee (for damage, say) is recorded by
  correcting the freight with a reason; there is no separate write-off entry.
- Refunds of paid freight on a cancelled booking are not tracked.
- Branches cannot be renamed or removed. Party names are free text: "Sharma
  Traders" and "Sharma Trader" are two parties (branch names are checked for
  look-alikes; party names are not).
- Carrier liability, claim notice periods and the 2011 rules are not applied.
- It is not advice, not a filing and is connected to nothing. A weight or amount
  typed wrongly stays wrong until corrected.
