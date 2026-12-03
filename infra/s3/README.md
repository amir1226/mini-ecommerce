# Local S3

S3 for local development and CI: the [AWS Emulator](https://github.com/aws/aws-emulator),
used by the [catalog](../../catalog/) for product images. It was chosen over permissive
mocks (Moto, S3Mock) because it enforces what the image upload relies on, like S3 does:
presigned form policies (size, type, key), bucket CORS and Block Public Access.

| File                  | Purpose |
|-----------------------|---------|
| `emulator.dockerfile` | Emulator image (`s3-emulator` in docker-compose) |
| `nginx.conf`          | Plain HTTP proxy in front of it (`s3`), on `localhost:9000` |

## How it is set up, and why

- **`--auth off`**: the emulator generates new credentials on every start, so the services
  could not be configured with them. Signatures and expiration of presigned requests are
  not checked then; form policies and CORS still are.
- **HTTP proxy**: the emulator only serves HTTPS, with a self-signed certificate valid for
  `localhost` and regenerated on every start, which neither the browser nor the other
  containers would trust. The proxy exposes it as `http://s3:9000` to the containers and
  `http://localhost:9000` to the browser.
- **Bucket**: created by the catalog itself (`S3_CREATE_BUCKET=true`) with CORS, the
  lifecycle rule and public read of `products/`. In AWS it is managed by the infrastructure
  code instead.
- **Data is kept in memory**: restarting the emulator (or Docker) deletes buckets and files,
  while products in Elasticsearch still point to them. The catalog recreates the bucket, and
  the `seed` service replaces the lost images with placeholders on the next
  `docker compose up`. Images uploaded by hand cannot be recovered.
- **Version**: the emulator is only published as "latest", so it cannot be pinned. The
  version in use is printed in its log (`docker compose logs s3-emulator`).

## In CI

There is no published image to run as a service container, so the `integration` job
installs the emulator package on the runner and the tests use it directly over HTTPS
(`https://localhost:9297`), trusting its CA through `AWS_CA_BUNDLE`.
