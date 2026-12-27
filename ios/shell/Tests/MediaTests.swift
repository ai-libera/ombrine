import Foundation
import Darwin
import VideoToolbox

private extension Data {
    mutating func add<T: FixedWidthInteger>(_ x: T) {
        Swift.withUnsafeBytes(of: x.littleEndian) { append(contentsOf: $0) }
    }
}

// Build with Sources/MediaService.swift on a Mac with Xcode and run from the repository root.
@main
struct MediaTests {
    static func main() throws {
        for malformed: [UInt8] in [[], [0], [1,0,0,0], [255,255,255,255]] {
            let accepted = malformed.withUnsafeBytes { bytes in
                var reader = MediaReader(bytes: bytes)
                return (try? reader.blob(1024)) != nil
            }
            precondition(!accepted)
        }
        let bytes: [UInt8] = [1, 2,0,0,0, 7,8]
        try bytes.withUnsafeBytes { raw in
            var reader = MediaReader(bytes: raw)
            let flag = try reader.flag()
            let blob = try reader.blob(2)
            try reader.finish()
            precondition(flag && blob == Data([7,8]))
        }
        var peer: Int32 = -1
        let invalidations = DispatchSemaphore(value: 0)
        var channel: UnsafeMutableRawPointer!
        let service = MediaService.start(background: false, invalidate: { session in
            VTDecompressionSessionInvalidate(session)
            invalidations.signal()
        }) { fds in
            channel = mmap(nil, MediaService.channelSize, PROT_READ | PROT_WRITE, MAP_SHARED, fds[1], 0)
            precondition(channel != nil && channel != MAP_FAILED)
            peer = dup(fds[0])
            var st = stat()
            precondition(fstat(fds[1], &st) == 0 && st.st_size == MediaService.size)
        }
        precondition(service != nil && peer >= 0)
        defer { service?.stop(); Darwin.close(peer); munmap(channel, MediaService.channelSize) }
        var timeout = timeval(tv_sec: 2, tv_usec: 0)
        precondition(setsockopt(peer, SOL_SOCKET, SO_RCVTIMEO, &timeout,
                               socklen_t(MemoryLayout<timeval>.size)) == 0)
        func exchange(_ words: [UInt32], _ payload: Data = Data()) -> [UInt8] {
            var request = Data()
            request.add(UInt32(words.count * 4 + payload.count))
            for word in words { request.add(word) }
            request.append(payload)
            let count = request.withUnsafeBytes { Darwin.write(peer, $0.baseAddress, $0.count) }
            precondition(count == request.count)
            var size: UInt32 = 0
            guard recv(peer, &size, 4, MSG_WAITALL) == 4 else { return [] }
            precondition((24...65536).contains(size))
            var reply = [UInt8](repeating: 0, count: Int(size))
            let n = reply.withUnsafeMutableBytes { recv(peer, $0.baseAddress, $0.count, MSG_WAITALL) }
            precondition(n == reply.count && reply[0] == 15 && reply[4] == UInt8(words[1]))
            return reply
        }
        let hello: [UInt32] = [1,1,0,.max, 1,2,UInt32(MediaService.channelSize),0,0,0]
        precondition(exchange(hello).count == 24)
        let probe = exchange([2,2,0,.max])
        precondition(probe.count > 37 && Data(probe[32..<37]) == Data("iosvt".utf8))
        // The first probe entry is H.264. Match its hardware/software selection.
        precondition(probe.count > 54 && Data(probe[49..<53]) == Data("h264".utf8))
        func open(_ id: UInt32, _ w: Int, _ h: Int) -> UInt8 {
            var body = Data()
            body.add(UInt32(5))
            body.append(contentsOf: "iosvt".utf8)
            body.add(Int64(probe[54]))
            body.add(UInt32(4))
            body.append(contentsOf: "h264".utf8)
            for n in [66, 10, 8, w, h] { body.add(Int64(n)) }
            body.append(Data(count: 1 + 4*8 + 3 + 4))
            return exchange([3,3,id,.max], body)[16]
        }
        precondition(open(1, 1600, 1600) == UInt8(MediaError.unsupported.rawValue))
        for (w, h) in [(1920,1080), (1080,1920), (1440,1440)] {
            precondition(open(1, w, h) == 0)
            precondition(exchange([7,7,1,.max])[16] == 0)
        }
        precondition(open(1, 100, 60) == 0 && open(2, 100, 60) == 0)

        // SPS, PPS and the two IDR slices of the shared Baseline fixture.
        let clip = try Data(contentsOf: URL(fileURLWithPath: "media/codec/video/h264/testdata/cb.h264"))
        func decode(_ id: UInt32, key: Bool) -> UInt8 {
            var sample = Data()
            sample.add(UInt32(key ? 2 : 0))
            if key {
                for range in [10..<34, 38..<42] {
                    sample.add(UInt32(range.count))
                    sample.append(clip[range])
                }
            }
            for range in [676..<1756, 1759..<2054] {
                sample.add(UInt32(range.count).bigEndian)
                sample.append(clip[range])
            }
            sample.copyBytes(to: channel.assumingMemoryBound(to: UInt8.self), count: sample.count)
            var body = Data(count: 16)
            body.append(key ? 1 : 0)
            body.add(Int64(sample.count))
            let reply = exchange([4,4,id,0], body)
            if reply[16] == 0 { precondition(reply[24] == 1) }
            return reply[16]
        }
        precondition(decode(1, key: true) == 0 && decode(2, key: true) == 0)
        // Leave decoder 2 paused while decoder 1 continues.
        precondition(decode(1, key: true) == 0)
        service?.memoryWarning()
        service?.memoryWarning()
        let needKey = UInt8(MediaError.needKey.rawValue)
        precondition(decode(1, key: false) == needKey)
        for _ in 0..<2 { precondition(invalidations.wait(timeout: .now()) == .success) }
        precondition(invalidations.wait(timeout: .now()) == .timedOut)
        precondition(decode(1, key: true) == 0)
        service?.setBackground(true)
        service?.memoryWarning()
        precondition(decode(2, key: true) == needKey)
        precondition(invalidations.wait(timeout: .now()) == .success)
        service?.setBackground(false)
        precondition(decode(2, key: false) == needKey)
        precondition(decode(2, key: true) == 0)
        precondition(exchange(hello).isEmpty)
        print("MediaTests passed")
    }
}
