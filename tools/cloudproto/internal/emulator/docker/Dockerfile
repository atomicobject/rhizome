FROM public.ecr.aws/amazonlinux/amazonlinux:2023-minimal@sha256:25794959aab7b0b78fc72e6d4efc8231edb514e90b776be67dd693d2f7ecbd84

ARG RPM_ARCH=aarch64

ADD https://downloads.aws.com/aws-emulator/packages/aws-emulator/LTS/aws-emulator-1.0.1289-1-${RPM_ARCH}.rpm /tmp/aws-emulator.rpm

RUN set -eu; \
    case "${RPM_ARCH}" in \
      aarch64) expected_sha256="64c86536218b544bde87b43067d8071de82a3593d1c91b8c3bb475dae5f95052" ;; \
      x86_64)  expected_sha256="6ccd4dc3cd312607caa897bd9640079ceb10875f3bacada39587b0a541dabb3f" ;; \
      *) echo "unsupported RPM_ARCH: ${RPM_ARCH}" >&2; exit 1 ;; \
    esac; \
    echo "${expected_sha256}  /tmp/aws-emulator.rpm" | sha256sum -c -; \
    rpm -i /tmp/aws-emulator.rpm; \
    rm -f /tmp/aws-emulator.rpm; \
    mkdir -p /home/emulator/.aws/emulator; \
    chown -R 1000:1000 /home/emulator

USER 1000
ENV HOME=/home/emulator EMULATOR_BIND_ADDRESS=0.0.0.0 EMULATOR_TELEMETRY=off
ENTRYPOINT ["aws-emulator"]
