// Verifies an Ed25519 signature: verify-ed25519.swift <public-key-base64> <signature-base64> <file>
// Exits 0 when it is valid, 1 when it is not.
import CryptoKit
import Foundation

let args = CommandLine.arguments
guard args.count == 4,
      let publicData = Data(base64Encoded: args[1]),
      let signature = Data(base64Encoded: args[2]),
      let message = FileManager.default.contents(atPath: args[3]),
      let key = try? Curve25519.Signing.PublicKey(rawRepresentation: publicData)
else {
    FileHandle.standardError.write(Data("verify-ed25519: bad arguments\n".utf8))
    exit(1)
}
exit(key.isValidSignature(signature, for: message) ? 0 : 1)
