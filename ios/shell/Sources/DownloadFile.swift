import Foundation
import Darwin

/// A private snapshot of the descriptor sent by the browser. Keep it alive
/// until the activity finishes, even if the user removes the original.
final class DownloadFile {
    let url: URL

    enum Failure: Error { case invalidName, invalidFile, copyFailed, publishFailed }

    init(fd: Int32, name: String, temporary: URL) throws {
        guard !name.isEmpty, name.utf8.count <= 200, !name.hasPrefix("."),
              name.rangeOfCharacter(from: CharacterSet(charactersIn: "/\\:")) == nil,
              !name.unicodeScalars.contains(where: CharacterSet.controlCharacters.contains)
        else { throw Failure.invalidName }

        var info = stat()
        guard fstat(fd, &info) == 0, (info.st_mode & mode_t(S_IFMT)) == mode_t(S_IFREG),
              info.st_size >= 0 else { throw Failure.invalidFile }

        let dir = temporary.appendingPathComponent(UUID().uuidString, isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: false)
        url = dir.appendingPathComponent(name, isDirectory: false)
        // APFS can snapshot a large file within the open request timeout
        // without allocating another file's worth of storage.
        if fclonefileat(fd, AT_FDCWD, url.path, 0) == 0 { return }
        do {
            let out = Darwin.open(url.path, O_WRONLY | O_CREAT | O_EXCL, 0o600)
            guard out >= 0 else { throw Failure.copyFailed }
            let target = FileHandle(fileDescriptor: out, closeOnDealloc: true)
            let source = FileHandle(fileDescriptor: fd, closeOnDealloc: false)
            // Bound the copy by the initial size even if the source grows.
            var left = info.st_size
            while left > 0 {
                try autoreleasepool {
                    guard let chunk = try source.read(upToCount: Int(min(left, 128 << 10))),
                          !chunk.isEmpty else { throw Failure.copyFailed }
                    try target.write(contentsOf: chunk)
                    left -= off_t(chunk.count)
                }
            }
            try target.close()
        } catch {
            try? FileManager.default.removeItem(at: dir)
            throw error
        }
    }

    deinit {
        try? FileManager.default.removeItem(at: url.deletingLastPathComponent())
    }

    func publish(in documents: URL) throws -> URL {
        // Both directories are in the app container. Link the completed copy
        // atomically without following or replacing an existing entry.
        for n in 0..<100 {
            let name = n == 0 ? url.lastPathComponent : "(\(n)) " + url.lastPathComponent
            let dst = documents.appendingPathComponent(name, isDirectory: false)
            if Darwin.link(url.path, dst.path) == 0 { return dst }
            if errno != EEXIST { break }
        }
        throw Failure.publishFailed
    }
}

/// Only the copy job and the activity controller retain the ticket. If UIKit
/// drops a presentation without calling completion, the slot becomes free.
final class ShareSlot {
    final class Ticket {}
    private let lock = NSLock()
    private weak var current: Ticket?

    func acquire() -> Ticket? {
        lock.lock()
        defer { lock.unlock() }
        guard current == nil else { return nil }
        let ticket = Ticket()
        current = ticket
        return ticket
    }

    func finish(_ ticket: Ticket) {
        lock.lock()
        defer { lock.unlock() }
        if current === ticket { current = nil }
    }
}
