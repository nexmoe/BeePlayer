import BeePlayerCore
import SwiftUI

/// Media source management for Jellyfin, Emby, Plex, WebDAV, S3/R2, and HTTP.
public struct SourcesView: View {
    @EnvironmentObject private var appState: CinemaAppState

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
                if let message = appState.sourceStatusMessage {
                    Text(message)
                        .font(.system(size: 20))
                        .foregroundStyle(CinemaTheme.textSecondary)
                }
                configuredSourcesSection
            }
            .padding(.horizontal, CinemaTheme.overscanHorizontal)
            .padding(.vertical, CinemaTheme.overscanVertical)
        }
        .background(CinemaTheme.canvas.ignoresSafeArea())
        .sheet(isPresented: $showManualAddSheet) {
            manualSourceSheet
        }
    }

    private var headerRow: some View {
        HStack(spacing: 20) {
            VStack(alignment: .leading, spacing: 6) {
                Text("Media Sources")
                    .font(.system(size: 42, weight: .bold))
                    .foregroundStyle(CinemaTheme.textPrimary)
                Text("Connect Jellyfin, Emby, Plex, WebDAV, S3/R2, or direct HTTP streams.")
                    .font(.system(size: 21))
                    .foregroundStyle(CinemaTheme.textSecondary)
            }

            Spacer()

            Button {
                showManualAddSheet = true
            } label: {
                Label("Add Source", systemImage: "plus")
            }
            .buttonStyle(CinemaPillButtonStyle(isPrimary: true))
        }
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
                                }
                                Text(source.endpoint)
                                    .font(.system(size: 18))
                                    .foregroundStyle(CinemaTheme.textSecondary)
                                    .lineLimit(1)
                            }

                            Spacer()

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

    // MARK: - Manual Source Sheet

    private var manualSourceSheet: some View {
        NavigationStack {
            Form {
                Section("Protocol") {
                    Picker("Type", selection: $draftKind) {
                        ForEach(MediaSourceKind.allCases.filter { ![.smb, .ftp, .sftp, .nfs].contains($0) }) { kind in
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
}
