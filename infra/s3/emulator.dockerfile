# AWS Emulator (https://github.com/aws/aws-emulator), used as a local S3 for product images.
FROM public.ecr.aws/amazonlinux/amazonlinux:2023-minimal

ADD https://downloads.aws.com/aws-emulator/packages/aws-emulator/LTS/latest/aws-emulator-x86_64.rpm /tmp/aws-emulator.rpm
RUN rpm -i /tmp/aws-emulator.rpm && rm /tmp/aws-emulator.rpm \
    && mkdir -p /home/emulator && chown 1000 /home/emulator

USER 1000
ENV HOME=/home/emulator EMULATOR_BIND_ADDRESS=0.0.0.0
EXPOSE 9297

# --auth off: the emulator regenerates its credentials on every start, so services
# could not have them in their configuration. Signatures and expiration of presigned
# URLs are not checked then, but presigned POST policies (size and content type)
# and bucket CORS still are, which is what the image upload flow relies on.
ENTRYPOINT ["aws-emulator", "-p", "9297", "--auth", "off", "--telemetry", "off"]
