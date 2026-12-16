# Nitro recipient helper

Static Linux ARM64 Go binary installed as `/recipient` inside confidential AWS reader guests. This directory is a nested Go module so NSM CBOR dependencies stay out of the root repository module.

## Runtime contract

Start `/recipient` once with no command-line arguments. It fails with exit code 2 if any argument is passed. At startup it opens `/dev/nsm` and generates one ephemeral 2048-bit RSA private key in memory. It accepts no external key input, environment override, or fallback mode.

Send one newline-delimited JSON object per request on standard input and read one newline-delimited JSON object on standard output.

- **Attestation request.** Send `{"nonce":"<base64>"}` to receive `{"document":"<base64>","public_key":"<base64>"}`. `public_key` is the DER-encoded RSA SubjectPublicKeyInfo for the process's ephemeral key, and `document` is the raw NSM `COSE_Sign1` attestation document.
- **Unwrap request.** Send `{"envelope":"<base64>"}` to decrypt a CMS `EnvelopedData` (RSAES-OAEP SHA-256 with AES-256-CBC) or `AuthEnvelopedData` (AES-256-GCM) envelope with the same ephemeral private key and receive `{"secret":"<base64>"}`. The parser accepts BER indefinite lengths and constructed `OCTET STRING` chunks emitted by AWS KMS and requires the decrypted secret to be exactly 32 bytes.
- **Errors.** Request errors return `{"error":"<reason>"}` without exposing private keys or decrypted plaintext. Framing errors (lines over 256 KiB) or write errors terminate the process with a non-zero exit code.

## Build and test

```sh
go vet ./...
go test -race -count=1 ./...
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go vet ./...
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags='-s -w' -o recipient .
```
