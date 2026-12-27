import Foundation
import Darwin
import VideoToolbox

// remote.StreamConn is little endian, unlike the outer shell protocol.
enum MediaError: UInt32, Error {
    case unsupported = 1, corrupt, tooLarge, needKey, budget, closed, protocolError
}

struct MediaReader {
    let bytes: UnsafeRawBufferPointer
    var offset = 0

    mutating func read<T: FixedWidthInteger>(_ type: T.Type) throws -> T {
        guard bytes.count - offset >= MemoryLayout<T>.size else { throw MediaError.protocolError }
        defer { offset += MemoryLayout<T>.size }
        return T(littleEndian: bytes.loadUnaligned(fromByteOffset: offset, as: T.self))
    }

    mutating func blob(_ limit: Int) throws -> Data {
        let n = Int(try read(UInt32.self))
        guard n <= limit, n <= bytes.count - offset else { throw MediaError.protocolError }
        defer { offset += n }
        return Data(bytes[offset..<(offset + n)])
    }

    mutating func flag() throws -> Bool {
        let b = try read(UInt8.self)
        guard b <= 1 else { throw MediaError.protocolError }
        return b == 1
    }

    func finish() throws {
        guard offset == bytes.count else { throw MediaError.protocolError }
    }
}

private extension Data {
    mutating func put<T: FixedWidthInteger>(_ value: T) {
        Swift.withUnsafeBytes(of: value.littleEndian) { append(contentsOf: $0) }
    }

    mutating func string(_ s: String) {
        put(UInt32(s.utf8.count))
        append(contentsOf: s.utf8)
    }
}

private struct MediaCodec {
    let name: String
    let type: CMVideoCodecType
    let profiles: [Int]
    let hardware: Bool

    static func probe() -> [MediaCodec] {
        var result: [MediaCodec] = []
        func add(_ name: String, _ type: CMVideoCodecType, _ profiles: [Int]) {
            // Only advertise acceleration where we can enforce it at session creation.
            var hw = false
            if #available(iOS 17, macOS 11, *) { hw = VTIsHardwareDecodeSupported(type) }
            if hw || name == "h264" || name == "hevc" {
                result.append(MediaCodec(name: name, type: type, profiles: profiles, hardware: hw))
            }
        }
        add("h264", kCMVideoCodecType_H264, [66, 77, 100])
        add("hevc", kCMVideoCodecType_HEVC, [1])
        add("vp9", kCMVideoCodecType_VP9, [0])
        add("av1", kCMVideoCodecType_AV1, [0])
        return result
    }

    func describe(_ out: inout Data) {
        out.string(name)
        out.append(0)
        out.put(Int64(hardware ? 1 : 2))
        out.append(1)
        out.put(UInt32(profiles.count))
        for profile in profiles { out.put(Int64(profile)) }
        out.put(UInt32(1))
        out.put(Int64(8))
        for n in [MediaDecoder.maxSide, MediaDecoder.maxSide, 0, 0] { out.put(Int64(n)) }
        out.append(0)
        out.put(Int64(0))
        out.put(Int64(0))
        out.append(contentsOf: [1, 0]) // decode order, progressive only
        out.put(Int64(0))
        out.append(contentsOf: [0, 1])
        out.put(Int64(MediaDecoder.maxPixels))
    }
}

private final class MediaDecoder {
    let codec: MediaCodec
    let width: Int
    let height: Int
    let config: Data
    private var sets: [Data] = []
    private var format: CMVideoFormatDescription?
    private var session: VTDecompressionSession?

    static let maxSide = 1920
    static let maxPixels = maxSide * 1088

    static func fits(_ w: Int, _ h: Int) -> Bool {
        (1...maxSide).contains(w) && (1...maxSide).contains(h) && w * h <= maxPixels
    }

    private let invalidate: (VTDecompressionSession) -> Void

    init(_ r: inout MediaReader, codecs: [MediaCodec],
         invalidate: @escaping (VTDecompressionSession) -> Void) throws {
        self.invalidate = invalidate
        guard try r.blob(16) == Data("iosvt".utf8) else { throw MediaError.protocolError }
        let accel = try r.read(Int64.self)
        let name = String(decoding: try r.blob(16), as: UTF8.self)
        let profile = Int(try r.read(Int64.self))
        _ = try r.read(Int64.self)
        let depth = try r.read(Int64.self)
        width = Int(try r.read(Int64.self))
        height = Int(try r.read(Int64.self))
        _ = try r.flag()
        for _ in 0..<4 { _ = try r.read(Int64.self) }
        for _ in 0..<3 { _ = try r.flag() }
        config = try r.blob(32768)
        try r.finish()
        guard let c = codecs.first(where: { $0.name == name }),
              accel == (c.hardware ? 1 : 2), c.profiles.contains(profile),
              depth == 8, Self.fits(width, height) else { throw MediaError.unsupported }
        codec = c
    }

    deinit { reset() }

    func reset() {
        if let session { invalidate(session) }
        session = nil
        format = nil
        sets = [] // Go sends the active parameter sets on every key frame.
    }

    private func description() throws -> CMVideoFormatDescription {
        switch codec.name {
        case "h264":
            guard sets.count >= 2 else { throw MediaError.needKey }
            return try CMVideoFormatDescription(h264ParameterSets: sets)
        case "hevc":
            guard sets.count == 3 else { throw MediaError.needKey }
            return try CMVideoFormatDescription(hevcParameterSets: sets)
        default:
            let vp9 = codec.name == "vp9"
            let record = vp9 ? Data([1,0,0,0, 0,0,0x82,2,2,2,0,0]) : config
            guard record.count >= 4 else { throw MediaError.unsupported }
            let ext = [kCMFormatDescriptionExtension_SampleDescriptionExtensionAtoms:
                       [vp9 ? "vpcC" : "av1C": record]] as CFDictionary
            var desc: CMVideoFormatDescription?
            guard CMVideoFormatDescriptionCreate(allocator: nil, codecType: codec.type,
                    width: Int32(width), height: Int32(height), extensions: ext,
                    formatDescriptionOut: &desc) == noErr, let desc else { throw MediaError.unsupported }
            return desc
        }
    }

    private func open() throws {
        let desc = try description()
        guard Self.fits(Int(desc.dimensions.width), Int(desc.dimensions.height)) else {
            throw MediaError.tooLarge
        }
        var spec: [CFString: Any] = [:]
        if #available(iOS 17, macOS 11, *), codec.hardware {
            spec[kVTVideoDecoderSpecification_RequireHardwareAcceleratedVideoDecoder] = true
        }
        let attrs = [kCVPixelBufferPixelFormatTypeKey: kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange]
        var vt: VTDecompressionSession?
        guard VTDecompressionSessionCreate(allocator: nil, formatDescription: desc,
                decoderSpecification: spec as CFDictionary, imageBufferAttributes: attrs as CFDictionary,
                outputCallback: nil, decompressionSessionOut: &vt) == noErr, let vt else {
            throw MediaError.unsupported
        }
        session = vt
        format = desc
    }

    func decode(_ channel: UnsafeMutableRawBufferPointer, length: Int, key: Bool,
                pts: Int64, duration: Int64) throws -> Data {
        guard length > 0, length <= channel.count else { throw MediaError.tooLarge }
        var r = MediaReader(bytes: UnsafeRawBufferPointer(rebasing: channel.prefix(length)))
        if codec.name == "h264" || codec.name == "hevc" {
            let count = Int(try r.read(UInt32.self))
            guard count <= 257 else { throw MediaError.tooLarge }
            if count > 0 {
                var next: [Data] = []
                for _ in 0..<count {
                    let set = try r.blob(65535)
                    guard !set.isEmpty, r.offset <= 1 << 20 else { throw MediaError.corrupt }
                    next.append(set)
                }
                if next != sets {
                    reset()
                    sets = next
                }
            }
        }
        if session == nil {
            guard key else { throw MediaError.needKey }
            try open()
        }
        guard let session, let format, let base = channel.baseAddress, r.offset < length else {
            throw MediaError.corrupt
        }
        // VT may retain the compressed data beyond the channel's lifetime.
        let size = length - r.offset
        var block: CMBlockBuffer?
        guard CMBlockBufferCreateWithMemoryBlock(allocator: nil, memoryBlock: nil,
                blockLength: size, blockAllocator: nil, customBlockSource: nil, offsetToData: 0,
                dataLength: size, flags: 0, blockBufferOut: &block) == noErr, let block,
              CMBlockBufferReplaceDataBytes(with: base.advanced(by: r.offset), blockBuffer: block,
                offsetIntoDestination: 0, dataLength: size) == noErr else { throw MediaError.budget }
        let timing = CMSampleTimingInfo(duration: CMTime(value: duration, timescale: 1_000_000_000),
            presentationTimeStamp: CMTime(value: pts, timescale: 1_000_000_000), decodeTimeStamp: .invalid)
        let sample = try CMSampleBuffer(dataBuffer: block, formatDescription: format,
            numSamples: 1, sampleTimings: [timing], sampleSizes: [size])
        // No asynchronous or temporal processing. Go owns the reorder queue.
        var image: CVPixelBuffer?
        let status = VTDecompressionSessionDecodeFrame(session, sampleBuffer: sample,
            flags: [], infoFlagsOut: nil) { status, _, buffer, _, _ in
                if status == noErr { image = buffer }
            }
        guard status == noErr, let image else {
            reset()
            throw MediaError.corrupt
        }
        return try pack(image, into: channel, pts: pts, duration: duration)
    }

    private func pack(_ image: CVPixelBuffer, into dst: UnsafeMutableRawBufferPointer,
                      pts: Int64, duration: Int64) throws -> Data {
        let w = CVPixelBufferGetWidth(image), h = CVPixelBufferGetHeight(image)
        guard Self.fits(w, h), CVPixelBufferGetPlaneCount(image) == 2,
              CVPixelBufferGetPixelFormatType(image) == kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange,
              CVPixelBufferLockBaseAddress(image, .readOnly) == kCVReturnSuccess else {
            throw MediaError.corrupt
        }
        defer { CVPixelBufferUnlockBaseAddress(image, .readOnly) }
        let cw = (w + 1) / 2, ch = (h + 1) / 2
        let ys = CVPixelBufferGetBytesPerRowOfPlane(image, 0)
        let cs = CVPixelBufferGetBytesPerRowOfPlane(image, 1)
        guard dst.count >= w*h + 2*cw*ch, (w...32768).contains(ys), (2*cw...32768).contains(cs),
              CVPixelBufferGetHeightOfPlane(image, 0) >= h, CVPixelBufferGetHeightOfPlane(image, 1) >= ch,
              let y = CVPixelBufferGetBaseAddressOfPlane(image, 0),
              let uv = CVPixelBufferGetBaseAddressOfPlane(image, 1)?.assumingMemoryBound(to: UInt8.self),
              let out = dst.baseAddress else { throw MediaError.corrupt }
        for row in 0..<h { memcpy(out + row*w, y + row*ys, w) }
        let u = w*h, v = u + cw*ch
        for row in 0..<ch {
            for x in 0..<cw {
                dst[u + row*cw + x] = uv[row*cs + 2*x]
                dst[v + row*cw + x] = uv[row*cs + 2*x + 1]
            }
        }
        var reply = Data()
        reply.put(UInt32(1))
        for n in [w,h,w,h,8] { reply.put(Int64(n)) }
        reply.append(0)
        reply.put(Int64(0))
        reply.put(pts)
        reply.put(duration)
        for _ in 0..<3 { reply.put(Int64(0)) }
        reply.append(contentsOf: [0,0])
        return reply
    }
}

final class MediaService {
    static let channelSize = 8 << 20
    static let size = 2 * channelSize
    // A timed-out native call cannot be killed. Bound even abandoned workers.
    private static let slots = DispatchSemaphore(value: 2)
    private let queue = DispatchQueue(label: "org.ombrine.browser.video")
    private let socket: Int32
    private let memory: UnsafeMutableRawBufferPointer
    private let invalidate: (VTDecompressionSession) -> Void
    private var background = false
    private var hello = false
    private var codecs: [MediaCodec]?
    private var decoders: [UInt32: MediaDecoder] = [:]

    private init(socket: Int32, address: UnsafeMutableRawPointer, background: Bool,
                 invalidate: @escaping (VTDecompressionSession) -> Void) {
        self.invalidate = invalidate
        self.socket = socket
        memory = UnsafeMutableRawBufferPointer(start: address, count: Self.size)
        self.background = background
    }

    deinit {
        Darwin.close(socket)
        if let base = memory.baseAddress { munmap(base, memory.count) }
        Self.slots.signal()
    }

    static func start(background: Bool,
                      invalidate: @escaping (VTDecompressionSession) -> Void = VTDecompressionSessionInvalidate,
                      reply: ([Int32]) -> Void) -> MediaService? {
        guard slots.wait(timeout: .now()) == .success else { return nil }
        var started = false
        defer { if !started { slots.signal() } }
        guard let file = tmpfile() else { return nil }
        defer { fclose(file) }
        let fd = fileno(file)
        var pair: [Int32] = [-1, -1]
        guard ftruncate(fd, off_t(size)) == 0,
              socketpair(AF_UNIX, SOCK_STREAM, 0, &pair) == 0 else { return nil }
        defer { Darwin.close(pair[1]) }
        var one: Int32 = 1
        for s in pair {
            _ = setsockopt(s, SOL_SOCKET, SO_NOSIGPIPE, &one, socklen_t(MemoryLayout<Int32>.size))
        }
        guard let address = mmap(nil, size, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0),
              address != MAP_FAILED else {
            Darwin.close(pair[0])
            return nil
        }
        let service = MediaService(socket: pair[0], address: address, background: background,
                                   invalidate: invalidate)
        started = true
        reply([pair[1], fd])
        DispatchQueue.global(qos: .userInitiated).async { service.run() }
        return service
    }

    func stop() { shutdown(socket, SHUT_RDWR) }

    // Serialize with decode, including the synchronous output callback and copy.
    // Keep decoder IDs alive so the next key frame can reopen each session.
    private func resetDecoders() {
        for d in decoders.values { d.reset() }
    }

    func memoryWarning() {
        queue.async { self.resetDecoders() }
    }

    func setBackground(_ value: Bool) {
        queue.async {
            self.background = value
            if value { self.resetDecoders() }
        }
    }

    private func receive(_ size: Int) throws -> Data {
        var data = Data(count: size)
        try data.withUnsafeMutableBytes { (buf: UnsafeMutableRawBufferPointer) in
            var pos = 0
            while pos < size {
                let n = Darwin.read(socket, buf.baseAddress! + pos, size - pos)
                guard n > 0 else { throw MediaError.closed }
                pos += n
            }
        }
        return data
    }

    private func run() {
        defer { stop() }
        do {
            while true {
                try autoreleasepool {
                    let size = try receive(4).withUnsafeBytes { Int(UInt32(littleEndian: $0.loadUnaligned(as: UInt32.self))) }
                    guard (16...65536).contains(size) else { throw MediaError.protocolError }
                    let message = try receive(size)
                    let reply = try queue.sync {
                        try autoreleasepool { try handle(message) }
                    }
                    var packet = Data()
                    packet.put(UInt32(reply.count))
                    packet.append(reply)
                    try packet.withUnsafeBytes { (buf: UnsafeRawBufferPointer) in
                        var pos = 0
                        while pos < buf.count {
                            let n = Darwin.write(socket, buf.baseAddress! + pos, buf.count - pos)
                            guard n > 0 else { throw MediaError.closed }
                            pos += n
                        }
                    }
                }
            }
        } catch { return }
    }

    private func handle(_ message: Data) throws -> Data {
        try message.withUnsafeBytes { bytes in
            var r = MediaReader(bytes: bytes)
            let op = try r.read(UInt16.self)
            guard try r.read(UInt16.self) == 0, (op == 1) != hello else { throw MediaError.protocolError }
            let token = try r.read(UInt32.self)
            let id = try r.read(UInt32.self)
            let channel = try r.read(UInt32.self)
            var reply = Data()
            reply.put(UInt32(15))
            reply.put(token)
            reply.put(id)
            reply.put(channel)
            do {
                let payload = try perform(op, id, channel, &r)
                reply.put(UInt64(0))
                reply.append(payload)
            } catch MediaError.protocolError {
                throw MediaError.protocolError
            } catch {
                reply.put(((error as? MediaError) ?? .corrupt).rawValue)
                reply.put(UInt32(0))
            }
            return reply
        }
    }

    private func perform(_ op: UInt16, _ id: UInt32, _ channel: UInt32,
                         _ r: inout MediaReader) throws -> Data {
        var out = Data()
        switch op {
        case 1:
            guard try r.read(UInt32.self) == 1, try r.read(UInt32.self) == 2,
                  try r.read(UInt64.self) == UInt64(Self.channelSize),
                  try r.read(UInt64.self) == 0 else { throw MediaError.protocolError }
            hello = true
        case 2:
            let list = codecs ?? MediaCodec.probe()
            codecs = list
            out.put(UInt32(1))
            out.string("iosvt")
            out.string("")
            out.put(UInt32(list.count))
            for c in list { c.describe(&out) }
        case 3:
            guard decoders.count < 2 else { throw MediaError.budget }
            guard id != 0, decoders[id] == nil else { throw MediaError.protocolError }
            let list = codecs ?? MediaCodec.probe()
            codecs = list
            decoders[id] = try MediaDecoder(&r, codecs: list, invalidate: invalidate)
        case 4:
            guard channel < 2, let decoder = decoders[id] else { throw MediaError.protocolError }
            let pts = try r.read(Int64.self)
            let duration = try r.read(Int64.self)
            let key = try r.flag()
            let length = Int(try r.read(Int64.self))
            try r.finish()
            guard !background else { throw MediaError.needKey }
            let start = Int(channel) * Self.channelSize
            let region = UnsafeMutableRawBufferPointer(rebasing: memory[start..<(start + Self.channelSize)])
            out = try decoder.decode(region, length: length, key: key, pts: pts, duration: duration)
        case 6:
            let discard = try r.flag()
            decoders[id]?.reset()
            if !discard { out = Data(count: 5) }
        case 7:
            decoders[id] = nil
        case 14:
            break
        default:
            throw MediaError.protocolError
        }
        try r.finish()
        return out
    }
}
