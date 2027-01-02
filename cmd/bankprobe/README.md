# bankprobe

**Prototype for issue #214. Never to be merged.** It finds out what your banks
really return through Enable Banking. It does not touch the app or its database.

## See it work first, without credentials

```pwsh
go run ./cmd/bankprobe demo
```

It runs every step against a fake bank with made-up movements, prints the report,
and checks that the report is right.

## The real run

The answers come only from this part. Everything is saved in
`$HOME\bankprobe-data`, outside the repository and readable only by you.

**Keep that folder when you finish: it may be the only copy of early 2026.** Never
publish anything in it except `report.md`.

### 1. Register the application (once)

1. Sign in at <https://enablebanking.com/sign-in/> and open **API applications**.
2. Add an application: environment **Production**, private key generated in the
   browser, redirect URL `https://localhost/bankprobe`. The form also asks for a
   description, a data protection email, and privacy and terms links.
3. The browser downloads the private key. Its name is the application ID.
4. Press **Activate by linking accounts** and link every account you want to test.
   An account that is not linked here is not returned later.

If the form refuses that redirect URL, register another address of your own and add
`-redirect <address>` to the command of step 2.

### 2. Save and check the credentials

```pwsh
go build -o "$HOME\bankprobe.exe" ./cmd/bankprobe
Set-Alias bankprobe "$HOME\bankprobe.exe"   # again in each new window
bankprobe setup -key "$HOME\Downloads\<application ID>.pem"
```

When it says **Ready**, delete the key from Downloads.

### 3. Connect each bank

```pwsh
bankprobe connect
```

Choose the bank, open the link, sign in, and paste the address where the browser
ends, even though that page does not load. The download starts at once. Repeat the
command for each bank.

It asks for your public IP address, which tells the bank that you are present. Give
it: without it, many banks allow only about 4 downloads a day.

If a download ends before it is complete, and not because of a rate limit, run
`bankprobe fetch -history` within the hour.

### 4. At least an hour later

```pwsh
bankprobe fetch
bankprobe fetch -history
```

The second one shows how much of the history is still open. If a bank reaches its
limit, the command stops by itself: wait for the next day.

### 5. The next day

```pwsh
bankprobe fetch
bankprobe compare
```

### 6. Connect one bank again

Do this after step 5: a new sign-in can cancel the previous one.

```pwsh
bankprobe connect -bank "<name of the bank>"
bankprobe compare
```

### 7. Check one card purchase by hand

The report only counts signs of card purchases. Look for a shop where you paid by
card in 2026, in each bank. This prints only a number:

```pwsh
(Select-String -Path "$HOME\bankprobe-data\downloads\*\*\page-*.json" -Pattern "<shop>" -AllMatches).Matches.Count
```

### 8. Paste the report in the issue

Paste `$HOME\bankprobe-data\report.md`. It has only counts, date ranges, field names
and error codes. The banks appear as Bank A, Bank B: `bankprobe compare -names` shows
their names, if you want to publish them.
