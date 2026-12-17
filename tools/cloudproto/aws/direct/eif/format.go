package eif

import (
	"bytes"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/crc32"
)

func MatchedFlagsForSandbox(cpuOvercommit bool) uint16 {
	if cpuOvercommit {
		return SandboxOvercommitMatchedFlags
	}
	return SandboxBaseMatchedFlags
}

func PCR0FlagFoldBytes(flags uint16) []byte {
	folded := flags &^ HdrArchARM64
	if folded == 0 {
		return nil
	}
	var out [2]byte
	binary.BigEndian.PutUint16(out[:], folded)
	return out[:]
}

func TPMExtendZeroSHA384(digest []byte) string {
	var buf [48]byte
	h := sha512.New384()
	_, _ = h.Write(buf[:])
	_, _ = h.Write(digest)
	return hex.EncodeToString(h.Sum(nil))
}

func ComputeMeasurements(kernel, cmdline []byte, ramdisks [][]byte, flags uint16, fullEIF []byte) Measurements {
	imageHasher := sha512.New384()
	bootstrapHasher := sha512.New384()
	appHasher := sha512.New384()

	_, _ = imageHasher.Write(kernel)
	_, _ = bootstrapHasher.Write(kernel)

	_, _ = imageHasher.Write(cmdline)
	_, _ = bootstrapHasher.Write(cmdline)

	for idx, rd := range ramdisks {
		_, _ = imageHasher.Write(rd)
		if idx == 0 {
			_, _ = bootstrapHasher.Write(rd)
		} else {
			_, _ = appHasher.Write(rd)
		}
	}

	if fold := PCR0FlagFoldBytes(flags); len(fold) > 0 {
		_, _ = imageHasher.Write(fold)
	}

	m := Measurements{
		PCR0: TPMExtendZeroSHA384(imageHasher.Sum(nil)),
		PCR1: TPMExtendZeroSHA384(bootstrapHasher.Sum(nil)),
		PCR2: TPMExtendZeroSHA384(appHasher.Sum(nil)),
	}
	if len(fullEIF) > 0 && (flags&HdrFlagPCIE) != 0 {
		sum := sha512.Sum384(fullEIF)
		m.PCR6 = TPMExtendZeroSHA384(sum[:])
	}
	return m
}

type eifBuildMetadata struct {
	BuildTime        string `json:"BuildTime"`
	BuildTool        string `json:"BuildTool"`
	BuildToolVersion string `json:"BuildToolVersion"`
	OperatingSystem  string `json:"OperatingSystem"`
	KernelVersion    string `json:"KernelVersion"`
}

type eifMetadata struct {
	ImageName      string           `json:"ImageName"`
	ImageVersion   string           `json:"ImageVersion"`
	BuildMetadata  eifBuildMetadata `json:"BuildMetadata"`
	DockerInfo     any              `json:"DockerInfo"`
	CustomMetadata any              `json:"CustomMetadata"`
}

func Build(kernel []byte, cmdline string, ramdisks [][]byte, opts BuildOptions) (Built, error) {
	if len(kernel) == 0 {
		return Built{}, fmt.Errorf("%w: kernel image must not be empty", ErrFormat)
	}
	for i := 0; i < len(cmdline); i++ {
		if cmdline[i] == 0 {
			return Built{}, fmt.Errorf("%w: kernel command line must not contain NUL bytes", ErrFormat)
		}
		if cmdline[i] >= 0x80 {
			return Built{}, fmt.Errorf("%w: kernel command line must be ASCII", ErrFormat)
		}
	}
	if len(ramdisks) == 0 {
		return Built{}, fmt.Errorf("%w: at least one ramdisk is required", ErrFormat)
	}
	if (opts.MatchedFlags & HdrArchARM64) != 0 {
		return Built{}, fmt.Errorf("%w: matched_flags must not include the architecture bit", ErrFormat)
	}

	defaultMem := opts.DefaultMem
	if defaultMem == 0 {
		defaultMem = 1024 * 1024 * 1024
	}
	defaultCPUs := opts.DefaultCPUs
	if defaultCPUs == 0 {
		defaultCPUs = 1
	}
	imageName := opts.ImageName
	if imageName == "" {
		imageName = "rhizome-cloudguest"
	}
	imageVersion := opts.ImageVersion
	if imageVersion == "" {
		imageVersion = "1.0"
	}
	kernelVersion := opts.KernelVersion
	if kernelVersion == "" {
		kernelVersion = AL2023KernelVersion
	}
	buildTime := opts.BuildTime
	if buildTime == "" {
		buildTime = DefaultBuildTime
	}

	var flags uint16
	if opts.ARM64 {
		flags = HdrArchARM64
	}
	flags |= opts.MatchedFlags

	cmdlineBytes := []byte(cmdline)
	metaBytes, err := json.Marshal(eifMetadata{
		ImageName:    imageName,
		ImageVersion: imageVersion,
		BuildMetadata: eifBuildMetadata{
			BuildTime:        buildTime,
			BuildTool:        "rhizome-direct-eif",
			BuildToolVersion: "1.0",
			OperatingSystem:  "Linux",
			KernelVersion:    kernelVersion,
		},
		DockerInfo:     nil,
		CustomMetadata: nil,
	})
	if err != nil {
		return Built{}, fmt.Errorf("%w: marshal metadata: %v", ErrFormat, err)
	}

	sections := make([]Section, 0, 3+len(ramdisks))
	sections = append(sections,
		Section{Type: SectionKernel, Payload: kernel},
		Section{Type: SectionCmdline, Payload: cmdlineBytes},
		Section{Type: SectionMetadata, Payload: metaBytes},
	)
	for _, rd := range ramdisks {
		sections = append(sections, Section{Type: SectionRamdisk, Payload: rd})
	}
	if len(sections) > MaxSections {
		return Built{}, fmt.Errorf("%w: section count %d exceeds %d", ErrFormat, len(sections), MaxSections)
	}

	var offsets [MaxSections]uint64
	var sizes [MaxSections]uint64
	cursor := uint64(HeaderSize)
	for idx, sec := range sections {
		offsets[idx] = cursor
		sizes[idx] = uint64(len(sec.Payload))
		cursor += SectionHeaderSize + uint64(len(sec.Payload))
	}
	if (flags&HdrFlagPCIE) != 0 && cursor > 0xFFFFFFFF {
		return Built{}, fmt.Errorf("%w: PCIE EIF extent %d exceeds 4 GiB limit", ErrFormat, cursor)
	}

	header := make([]byte, HeaderSize)
	copy(header[0:4], Magic)
	binary.BigEndian.PutUint16(header[4:6], Version)
	binary.BigEndian.PutUint16(header[6:8], flags)
	binary.BigEndian.PutUint64(header[8:16], defaultMem)
	binary.BigEndian.PutUint64(header[16:24], defaultCPUs)
	binary.BigEndian.PutUint16(header[24:26], 0)
	binary.BigEndian.PutUint16(header[26:28], uint16(len(sections)))
	pos := 28
	for i := 0; i < MaxSections; i++ {
		binary.BigEndian.PutUint64(header[pos:pos+8], offsets[i])
		pos += 8
	}
	for i := 0; i < MaxSections; i++ {
		binary.BigEndian.PutUint64(header[pos:pos+8], sizes[i])
		pos += 8
	}
	binary.BigEndian.PutUint32(header[pos:pos+4], 0)

	var body bytes.Buffer
	body.Grow(int(cursor - HeaderSize))
	var secHdr [SectionHeaderSize]byte
	for _, sec := range sections {
		binary.BigEndian.PutUint16(secHdr[0:2], sec.Type)
		binary.BigEndian.PutUint16(secHdr[2:4], 0)
		binary.BigEndian.PutUint64(secHdr[4:12], uint64(len(sec.Payload)))
		body.Write(secHdr[:])
		body.Write(sec.Payload)
	}
	bodyBytes := body.Bytes()

	crc := crc32.ChecksumIEEE(header[:CRC32Offset])
	crc = crc32.Update(crc, crc32.IEEETable, bodyBytes)
	binary.BigEndian.PutUint32(header[CRC32Offset:HeaderSize], crc)

	eifBytes := make([]byte, 0, HeaderSize+len(bodyBytes))
	eifBytes = append(eifBytes, header...)
	eifBytes = append(eifBytes, bodyBytes...)

	measurements := ComputeMeasurements(kernel, cmdlineBytes, ramdisks, flags, eifBytes)
	return Built{
		Data:         eifBytes,
		SHA256:       SHA256Bytes(eifBytes),
		Flags:        flags,
		Measurements: measurements,
	}, nil
}

func Parse(data []byte) (Parsed, error) {
	if len(data) < HeaderSize {
		return Parsed{}, fmt.Errorf("%w: EIF data shorter than %d-byte header", ErrFormat, HeaderSize)
	}
	if string(data[0:4]) != Magic {
		return Parsed{}, fmt.Errorf("%w: invalid EIF magic %q", ErrFormat, data[0:4])
	}

	version := binary.BigEndian.Uint16(data[4:6])
	flags := binary.BigEndian.Uint16(data[6:8])
	defaultMem := binary.BigEndian.Uint64(data[8:16])
	defaultCPUs := binary.BigEndian.Uint64(data[16:24])
	numSections := binary.BigEndian.Uint16(data[26:28])
	if numSections > MaxSections {
		return Parsed{}, fmt.Errorf("%w: invalid section count %d", ErrFormat, numSections)
	}

	var offsets [MaxSections]uint64
	var sizes [MaxSections]uint64
	pos := 28
	for i := 0; i < MaxSections; i++ {
		offsets[i] = binary.BigEndian.Uint64(data[pos : pos+8])
		pos += 8
	}
	for i := 0; i < MaxSections; i++ {
		sizes[i] = binary.BigEndian.Uint64(data[pos : pos+8])
		pos += 8
	}
	storedCRC := binary.BigEndian.Uint32(data[CRC32Offset:HeaderSize])

	computedCRC := crc32.ChecksumIEEE(data[:CRC32Offset])
	computedCRC = crc32.Update(computedCRC, crc32.IEEETable, data[HeaderSize:])
	if computedCRC != storedCRC {
		return Parsed{}, fmt.Errorf("%w: EIF CRC32 mismatch: stored 0x%08x, computed 0x%08x", ErrFormat, storedCRC, computedCRC)
	}

	totalLen := uint64(len(data))
	sections := make([]Section, 0, numSections)
	var kernelBytes, cmdlineBytes []byte
	var ramdisks [][]byte
	extent := uint64(HeaderSize)

	for idx := uint16(0); idx < numSections; idx++ {
		off := offsets[idx]
		sz := sizes[idx]
		if off < HeaderSize || off > totalLen || totalLen-off < SectionHeaderSize || totalLen-off-SectionHeaderSize < sz {
			return Parsed{}, fmt.Errorf("%w: EIF section %d extends past EOF", ErrFormat, idx)
		}
		secType := binary.BigEndian.Uint16(data[off : off+2])
		secSize := binary.BigEndian.Uint64(data[off+4 : off+12])
		if secSize != sz {
			return Parsed{}, fmt.Errorf("%w: EIF section %d size mismatch: header=%d, section=%d", ErrFormat, idx, sz, secSize)
		}
		payloadStart := off + SectionHeaderSize
		payloadEnd := payloadStart + sz
		payload := append([]byte(nil), data[payloadStart:payloadEnd]...)
		sections = append(sections, Section{Type: secType, Payload: payload})
		if payloadEnd > extent {
			extent = payloadEnd
		}
		switch secType {
		case SectionKernel:
			kernelBytes = payload
		case SectionCmdline:
			cmdlineBytes = payload
		case SectionRamdisk:
			ramdisks = append(ramdisks, payload)
		}
	}

	measurements := ComputeMeasurements(kernelBytes, cmdlineBytes, ramdisks, flags, data[:extent])
	return Parsed{
		Version:      version,
		Flags:        flags,
		DefaultMem:   defaultMem,
		DefaultCPUs:  defaultCPUs,
		Sections:     sections,
		CRC32:        storedCRC,
		Measurements: measurements,
	}, nil
}
