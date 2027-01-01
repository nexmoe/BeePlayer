import BeePlayerCore
import CoreImage.CIFilterBuiltins
import SwiftUI

#if canImport(UIKit)
import UIKit
#endif

/// Media server & Cloud Sync source management (Jellyfin, Emby, Plex, WebDAV, S3/R2, HTTP)
/// with minimal-typing LAN QR pairing sheet so users enter credentials from their phone.
public struct SourcesView: View {
    @EnvironmentObject private var appState: CinemaAppState

    @State private var showQRPairingSheet = false
    @State private var showManualAddSheet = false
    @State private var draftKind: MediaSourceKind = .jellyfin
    @State private var draftName: String = ""
    @State private var draftEndpoint: String = ""
    @State private var draftUsername: String = ""
    @State private var draftPassword: String = ""
    @State private var draftToken: String = ""
    @State private var draftBucket: String = ""
    @State private var draftRegion: String = "auto"

    public init() {}

    public var body: some View {
        ScrollView(.vertical, showsIndicators: false) {
            VStack(alignment: .leading, spacing: 34) {
                headerRow
                cloudSyncCard
                configuredSourcesSection
            }
            .padding(.horizontal, CinemaTheme.overscanHorizontal)
            .padding(.vertical, CinemaTheme.overscanVertical)
        }
        .background(CinemaTheme.canvas.ignoresSafeArea())
        .sheet(isPresented: $showQRPairingSheet, onDismiss: {
            appState.stopLANPairingServer()
        }) {
            lanQRPairingSheet
        }
        .sheet(isPresented: $showManualAddSheet) {
            manualSourceSheet
        }
    }

    private var headerRow: some View {
        HStack(spacing: 20) {
            VStack(alignment: .leading, spacing: 6) {
                Text("Media Sources & Sync")
                    .font(.system(size: 42, weight: .bold))
                    .foregroundStyle(CinemaTheme.textPrimary)
                Text("Connect Jellyfin, Emby, Plex, WebDAV, S3/R2, or direct HTTP streams.")
                    .font(.system(size: 21))
                    .foregroundStyle(CinemaTheme.textSecondary)
            }

            Spacer()

            Button {
                appState.startLANPairingServer()
                showQRPairingSheet = true
            } label: {
                Label("Phone QR Setup", systemImage: "qrcode")
            }
            .buttonStyle(CinemaPillButtonStyle(isPrimary: true))

            Button {
                showManualAddSheet = true
            } label: {
                Label("Add Manually", systemImage: "plus")
            }
            .buttonStyle(CinemaPillButtonStyle(isPrimary: false))
        }
    }

    private var cloudSyncCard: some View {
        HStack(spacing: 28) {
            VStack(alignment: .leading, spacing: 10) {
                HStack(spacing: 12) {
                    Image(systemName: "arrow.triangle.2.circlepath.icloud.fill")
                        .font(.system(size: 32))
                        .foregroundStyle(CinemaTheme.accentBright)
                    Text("BeePlayer Cloud Sync (v1 Protocol)")
                        .font(.system(size: 28, weight: .bold))
                        .foregroundStyle(CinemaTheme.textPrimary)
                }

                Text("Device ID: \(appState.deviceID) · Keychain + CloudKit backup protects against tvOS Caches purges.")
                    .font(.system(size: 19))
                    .foregroundStyle(CinemaTheme.textSecondary)

                Text(appState.syncStatusMessage)
                    .font(.system(size: 18, weight: .medium))
                    .foregroundStyle(CinemaTheme.accentBright)
            }

            Spacer()

            Button {
                Task { await appState.performCloudSync() }
            } label: {
                if appState.isSyncing {
                    ProgressView()
                } else {
                    Label("Sync Now", systemImage: "arrow.clockwise")
                }
            }
            .buttonStyle(CinemaPillButtonStyle(isPrimary: true))

            Button {
                Task { await appState.refreshAllSources() }
            } label: {
                Label("Refresh All", systemImage: "tray.and.arrow.down")
            }
            .buttonStyle(CinemaPillButtonStyle(isPrimary: false))
        }
        .padding(30)
        .background(
            RoundedRectangle(cornerRadius: 24, style: .continuous)
                .fill(CinemaTheme.glassFill)
                .overlay(RoundedRectangle(cornerRadius: 24).strokeBorder(CinemaTheme.glassBorder, lineWidth: 1))
        )
    }

    private var configuredSourcesSection: some View {
        VStack(alignment: .leading, spacing: 20) {
            Text("Configured Sources (\(appState.sources.count))")
                .font(.system(size: 30, weight: .bold))
                .foregroundStyle(CinemaTheme.textPrimary)

            if appState.sources.isEmpty {
                VStack(spacing: 14) {
                    Image(systemName: "externaldrive.badge.plus")
                        .font(.system(size: 52))
                        .foregroundStyle(CinemaTheme.textMuted)
                    Text("No Servers Added Yet")
                        .font(.system(size: 26, weight: .semibold))
                        .foregroundStyle(CinemaTheme.textPrimary)
                    Text("Use Phone QR Setup to paste Jellyfin, Emby, Plex, WebDAV, or S3/R2 credentials in seconds.")
                        .font(.system(size: 20))
                        .foregroundStyle(CinemaTheme.textSecondary)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 64)
                .background(RoundedRectangle(cornerRadius: 24).fill(CinemaTheme.surface))
            } else {
                LazyVStack(spacing: 18) {
                    ForEach(appState.sources) { source in
                        HStack(spacing: 22) {
                            Image(systemName: source.kind.systemImage)
                                .font(.system(size: 30))
                                .foregroundStyle(CinemaTheme.accentBright)
                                .frame(width: 56, height: 56)
                                .background(RoundedRectangle(cornerRadius: 16).fill(CinemaTheme.elevatedSurface))

                            VStack(alignment: .leading, spacing: 4) {
                                HStack(spacing: 10) {
                                    Text(source.name)
                                        .font(.system(size: 24, weight: .semibold))
                                        .foregroundStyle(CinemaTheme.textPrimary)
                                    Text(source.kind.displayName)
                                        .font(.system(size: 16, weight: .bold))
                                        .padding(.horizontal, 10)
                                        .padding(.vertical, 4)
                                        .background(Capsule().fill(CinemaTheme.accent.opacity(0.25)))
                                        .foregroundStyle(CinemaTheme.accentBright)
                                    if appState.settings.syncSourceID == source.id {
                                        Text("SYNC HUB")
                                            .font(.system(size: 14, weight: .bold))
                                            .padding(.horizontal, 10)
                                            .padding(.vertical, 4)
                                            .background(Capsule().fill(CinemaTheme.accent))
                                            .foregroundStyle(.white)
                                    }
                                }
                                Text(source.endpoint)
                                    .font(.system(size: 18))
                                    .foregroundStyle(CinemaTheme.textSecondary)
                                    .lineLimit(1)
                            }

                            Spacer()

                            if source.kind == .webdav || source.kind == .s3 {
                                Button {
                                    appState.settings.syncSourceID = source.id
                                    appState.persistState()
                                } label: {
                                    Text(appState.settings.syncSourceID == source.id ? "Sync Active" : "Use for Sync")
                                }
                                .buttonStyle(CinemaPillButtonStyle(isPrimary: appState.settings.syncSourceID == source.id))
                            }

                            Button(role: .destructive) {
                                appState.removeSource(source)
                            } label: {
                                Image(systemName: "trash")
                            }
                            .buttonStyle(CinemaPillButtonStyle(isPrimary: false))
                        }
                        .padding(24)
                        .background(
                            RoundedRectangle(cornerRadius: 20, style: .continuous)
                                .fill(CinemaTheme.surface)
                                .overlay(RoundedRectangle(cornerRadius: 20).strokeBorder(CinemaTheme.glassBorder, lineWidth: 1))
                        )
                    }
                }
            }
        }
    }

    // MARK: - LAN QR Pairing Sheet

    private var lanQRPairingSheet: some View {
        HStack(spacing: 60) {
            VStack(spacing: 20) {
                if let urlString = appState.pairingURLString, let qrImage = generateQRCode(from: urlString) {
                    Image(uiImage: qrImage)
                        .interpolation(.none)
                        .resizable()
                        .frame(width: 340, height: 340)
                        .padding(24)
                        .background(RoundedRectangle(cornerRadius: 28).fill(Color.white))
                } else {
                    ProgressView()
                        .frame(width: 340, height: 340)
                }

                Text(appState.pairingURLString ?? "Starting local pairing server…")
                    .font(.system(size: 24, weight: .semibold, design: .monospaced))
                    .foregroundStyle(CinemaTheme.accentBright)
            }

            VStack(alignment: .leading, spacing: 20) {
                Text("Scan with iPhone or Android")
                    .font(.system(size: 40, weight: .bold))
                    .foregroundStyle(CinemaTheme.textPrimary)

                Text("Avoid typing long URLs or API keys with the Siri Remote. Scan this QR code on the same Wi-Fi network to push Jellyfin, Emby, Plex, WebDAV, S3/R2, or direct stream URLs straight to BeePlayer.")
                    .font(.system(size: 22))
                    .foregroundStyle(CinemaTheme.textSecondary)
                    .frame(maxWidth: 620, alignment: .leading)

                Text(appState.pairingStatusMessage)
                    .font(.system(size: 20, weight: .medium))
                    .foregroundStyle(CinemaTheme.accentBright)

                Button {
                    showQRPairingSheet = false
                } label: {
                    Text("Done")
                }
                .buttonStyle(CinemaPillButtonStyle(isPrimary: true))
                .padding(.top, 12)
            }
        }
        .padding(60)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(CinemaTheme.canvas.ignoresSafeArea())
    }

    // MARK: - Manual Source Sheet

    private var manualSourceSheet: some View {
        NavigationStack {
            Form {
                Section("Protocol") {
                    Picker("Type", selection: $draftKind) {
                        ForEach(MediaSourceKind.allCases) { kind in
                            Text(kind.displayName).tag(kind)
                        }
                    }
                }

                Section("Connection") {
                    TextField("Display Name", text: $draftName)
                    TextField("Endpoint URL (https://...)", text: $draftEndpoint)
                    if draftKind == .s3 {
                        TextField("Bucket", text: $draftBucket)
                        TextField("Region (e.g. auto / us-east-1)", text: $draftRegion)
                    }
                }

                Section("Credentials (Stored in Keychain)") {
                    if draftKind != .http {
                        TextField(draftKind == .s3 ? "Access Key ID" : "Username", text: $draftUsername)
                        SecureField(draftKind == .s3 ? "Secret Access Key" : "Password", text: $draftPassword)
                        TextField("API / Bearer Token (optional)", text: $draftToken)
                    }
                }

                Section {
                    Button("Save Source") {
                        saveManualSource()
                        showManualAddSheet = false
                    }
                    .disabled(draftEndpoint.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)

                    Button("Cancel", role: .cancel) {
                        showManualAddSheet = false
                    }
                }
            }
            .navigationTitle("Add Media Source")
        }
    }

    private func saveManualSource() {
        let id = "\(draftKind.rawValue)-\(UUID().uuidString.prefix(6).lowercased())"
        let source = MediaSource(
            id: id,
            kind: draftKind,
            name: draftName.isEmpty ? draftKind.displayName : draftName,
            endpoint: draftEndpoint.trimmingCharacters(in: .whitespacesAndNewlines),
            username: draftKind == .s3 ? nil : (draftUsername.isEmpty ? nil : draftUsername),
            bucket: draftKind == .s3 ? draftBucket : nil,
            region: draftKind == .s3 ? draftRegion : nil,
            forcePathStyle: draftKind == .s3
        )
        let secret = SourceSecret(
            accessToken: draftToken.isEmpty ? nil : draftToken,
            password: draftKind == .s3 ? nil : (draftPassword.isEmpty ? nil : draftPassword),
            accessKeyID: draftKind == .s3 ? draftUsername : nil,
            secretAccessKey: draftKind == .s3 ? draftPassword : nil
        )
        appState.addSource(source, secret: secret)
        draftName = ""
        draftEndpoint = ""
        draftUsername = ""
        draftPassword = ""
        draftToken = ""
    }

    private func generateQRCode(from string: String) -> UIImage? {
        let context = CIContext()
        let filter = CIFilter.qrCodeGenerator()
        filter.message = Data(string.utf8)
        filter.correctionLevel = "M"
        guard let outputImage = filter.outputImage else { return nil }
        let scaled = outputImage.transformed(by: CGAffineTransform(scaleX: 10, y: 10))
        guard let cgImage = context.createCGImage(scaled, from: scaled.extent) else { return nil }
        return UIImage(cgImage: cgImage)
    }
}
