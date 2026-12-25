# frozen_string_literal: true

# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

require "base64"
require "fileutils"
require "json"
require "rubygems"
require "tmpdir"
require "yaml"

module ObserveFastlane
  class ConfigurationError < StandardError; end
  class UnsupportedIOSSDKError < StandardError; end
  class UnsupportedMacOSSDKError < StandardError; end

  # Single source of truth for iOS and macOS SDK floors matching Xcode 27.0+,
  # app/scripts/check-xcode-version.sh, and the hosted xcode-27 runner image.
  # These are floors, not pins: newer SDKs are accepted automatically.
  MIN_IOS_SDK_VERSION = Gem::Version.new("27.0")
  MIN_MACOS_SDK_VERSION = Gem::Version.new("27.0")

  IOS_APP_TARGET = "ObserveApp"
  MAC_APP_TARGET = "ObserveMacApp"
  MAC_APP_NAME = "Observe"
  MAC_PRODUCT_MODULE_NAME = "ObserveMacApp"
  WIDGETS_TARGET = "ObserveWidgets"

  IOS_APP_BUNDLE_ID = "games.cafecito.platform.observe"
  IOS_WIDGETS_BUNDLE_ID = "games.cafecito.platform.observe.widgets"
  IOS_BUNDLE_IDS = [IOS_APP_BUNDLE_ID, IOS_WIDGETS_BUNDLE_ID].freeze

  MAC_APP_BUNDLE_ID = "games.cafecito.platform.observe.mac"
  MAC_WIDGETS_BUNDLE_ID = "games.cafecito.platform.observe.mac.widgets"
  MAC_BUNDLE_IDS = [MAC_APP_BUNDLE_ID, MAC_WIDGETS_BUNDLE_ID].freeze

  APP_GROUP_BASE_ID = "group.games.cafecito.platform.observe"
  MAC_APP_GROUP_ID = "$(TeamIdentifierPrefix)#{APP_GROUP_BASE_ID}"
  MAC_KEYCHAIN_ACCESS_GROUP = "$(AppIdentifierPrefix)#{MAC_APP_BUNDLE_ID}"
  DEVELOPER_ID_SIGN_IDENTITY = "Developer ID Application"

  MARKETING_VERSION_PATTERN = /\A\d+(?:\.\d+){1,2}\z/.freeze
  BUILD_NUMBER_PATTERN = /\A[1-9]\d*\z/.freeze
  NOTARY_TIMEOUT_PATTERN = /\A[1-9]\d*[smh]?\z/.freeze
  PEM_HEADER_PATTERN = /-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----/.freeze

  module_function

  def min_sdk_version(sdk)
    case sdk.to_s.strip.downcase
    when "iphoneos", "ios"
      MIN_IOS_SDK_VERSION
    when "macosx", "macos"
      MIN_MACOS_SDK_VERSION
    else
      raise ArgumentError, "unsupported SDK #{sdk.inspect}: expected iphoneos or macosx"
    end
  end

  def parse_sdk_version(value, label:)
    text = value.to_s.strip
    raise ArgumentError, "could not parse #{label} SDK version: #{value.inspect}" if text.empty?

    Gem::Version.new(text)
  rescue ArgumentError
    raise ArgumentError, "could not parse #{label} SDK version: #{value.inspect}"
  end

  def parse_ios_sdk_version(value)
    parse_sdk_version(value, label: "iPhoneOS")
  end

  def parse_macos_sdk_version(value)
    parse_sdk_version(value, label: "macOS")
  end

  def validate_ios_sdk!(sdk_version:, xcode_path:, minimum: MIN_IOS_SDK_VERSION)
    parsed = parse_ios_sdk_version(sdk_version)
    return parsed if parsed >= minimum

    raise UnsupportedIOSSDKError,
          "selected iOS SDK is too old: Xcode at #{xcode_path} provides " \
          "iPhoneOS SDK #{sdk_version.to_s.strip}, but Observe requires " \
          "iPhoneOS SDK #{minimum} or later. Select Xcode #{minimum.segments.first} or newer " \
          "before archiving/uploading."
  end

  def validate_macos_sdk!(sdk_version:, xcode_path:, minimum: MIN_MACOS_SDK_VERSION)
    parsed = parse_macos_sdk_version(sdk_version)
    return parsed if parsed >= minimum

    raise UnsupportedMacOSSDKError,
          "selected macOS SDK is too old: Xcode at #{xcode_path} provides " \
          "macOS SDK #{sdk_version.to_s.strip}, but Observe requires " \
          "macOS SDK #{minimum} or later. Select Xcode #{minimum.segments.first} or newer " \
          "before building/notarizing."
  end

  def resolve_marketing_version(explicit: nil, env: ENV, project_yml_path: nil)
    raw = explicit.to_s.strip
    raw = env["VERSION"].to_s.strip if raw.empty?

    if raw.empty? && project_yml_path && File.exist?(project_yml_path)
      spec = YAML.safe_load(File.read(project_yml_path)) || {}
      raw = spec.dig("settings", "base", "MARKETING_VERSION").to_s.strip
    end

    normalized = raw.sub(/\Av/, "")
    unless MARKETING_VERSION_PATTERN.match?(normalized)
      raise ConfigurationError,
            "invalid marketing version #{raw.inspect}: expected numeric X.Y or X.Y.Z " \
            "(for example 0.1.0 or v0.1.0)"
    end

    normalized
  end

  def next_build_number(explicit: nil, env: ENV, latest_testflight_build: nil)
    raw = explicit.to_s.strip
    raw = env["BUILD_NUMBER"].to_s.strip if raw.empty?

    unless raw.empty?
      unless BUILD_NUMBER_PATTERN.match?(raw)
        raise ConfigurationError,
              "invalid BUILD_NUMBER #{raw.inspect}: expected a positive integer"
      end
      return raw
    end

    latest = latest_testflight_build.to_i
    (latest.positive? ? latest + 1 : 1).to_s
  end

  def resolve_api_key_params(env: ENV, ios_dir:)
    raw_content = env["APP_STORE_CONNECT_API_KEY_CONTENT"].to_s.strip
    raw_path = env["APP_STORE_CONNECT_API_KEY_PATH"].to_s.strip

    if raw_path.empty? && !raw_content.empty?
      key_id = require_env(env, "APP_STORE_CONNECT_API_KEY_ID")
      issuer_id = require_env(env, "APP_STORE_CONNECT_API_KEY_ISSUER_ID")
      return {
        key_id: key_id,
        issuer_id: issuer_id,
        key_content: raw_content,
        is_key_content_base64: !pem_key_content?(raw_content)
      }
    end

    candidate = raw_path.empty? ? "fastlane/api_key.json" : raw_path
    key_path = File.expand_path(candidate, ios_dir)
    unless File.exist?(key_path)
      raise ConfigurationError,
            "App Store Connect API key file not found: #{key_path} " \
            "(set APP_STORE_CONNECT_API_KEY_PATH or APP_STORE_CONNECT_API_KEY_CONTENT)"
    end

    if File.extname(key_path).downcase == ".json"
      return parse_api_key_json(key_path)
    end

    {
      key_id: require_env(env, "APP_STORE_CONNECT_API_KEY_ID"),
      issuer_id: require_env(env, "APP_STORE_CONNECT_API_KEY_ISSUER_ID"),
      key_filepath: key_path
    }
  end

  def api_key_env_configured?(env: ENV)
    %w[
      APP_STORE_CONNECT_API_KEY_ID
      APP_STORE_CONNECT_API_KEY_ISSUER_ID
      APP_STORE_CONNECT_API_KEY_PATH
      APP_STORE_CONNECT_API_KEY_CONTENT
    ].any? { |key| !env[key].to_s.strip.empty? }
  end

  def parse_api_key_json(key_path)
    payload = JSON.parse(File.read(key_path))
    raise ConfigurationError, "API key JSON #{key_path} must contain a JSON object" unless payload.is_a?(Hash)

    key_id = payload["key_id"].to_s.strip
    issuer_id = payload["issuer_id"].to_s.strip
    key_content = (payload["key"] || payload["key_content"]).to_s.strip

    missing = []
    missing << "key_id" if key_id.empty?
    missing << "issuer_id" if issuer_id.empty?
    missing << "key" if key_content.empty?
    unless missing.empty?
      raise ConfigurationError,
            "API key JSON #{key_path} is missing required field(s): #{missing.join(', ')}"
    end

    is_base64 =
      if payload.key?("is_key_content_base64") && !payload["is_key_content_base64"].nil?
        !!payload["is_key_content_base64"]
      else
        !pem_key_content?(key_content)
      end

    params = {
      key_id: key_id,
      issuer_id: issuer_id,
      key_content: key_content,
      is_key_content_base64: is_base64
    }
    params[:in_house] = !!payload["in_house"] if payload.key?("in_house") && !payload["in_house"].nil?
    params[:duration] = payload["duration"] if payload.key?("duration") && !payload["duration"].nil?
    params
  rescue JSON::ParserError => e
    raise ConfigurationError, "invalid API key JSON #{key_path}: #{e.message}"
  end

  def resolve_team_id(bundle_id:, env: ENV)
    explicit = env["APPLE_TEAM_ID"].to_s.strip
    return explicit unless explicit.empty?

    from_match = env["sigh_#{bundle_id}_appstore_team-id"].to_s.strip
    return from_match unless from_match.empty?

    raise ConfigurationError,
          "APPLE_TEAM_ID is not set and match did not populate sigh_#{bundle_id}_appstore_team-id"
  end

  def resolve_mac_team_id(bundle_id: MAC_APP_BUNDLE_ID, env: ENV)
    explicit = env["APPLE_TEAM_ID"].to_s.strip
    return explicit unless explicit.empty?

    from_match = env["sigh_#{bundle_id}_developer_id_macos_team-id"].to_s.strip
    return from_match unless from_match.empty?

    raise ConfigurationError,
          "APPLE_TEAM_ID is not set and match did not populate sigh_#{bundle_id}_developer_id_macos_team-id"
  end

  def resolve_provisioning_profile(bundle_id:, env: ENV)
    from_match = env["sigh_#{bundle_id}_appstore_profile-name"].to_s.strip
    return from_match unless from_match.empty?

    "match AppStore #{bundle_id}"
  end

  def resolve_mac_provisioning_profile(bundle_id:, env: ENV)
    from_match = env["sigh_#{bundle_id}_developer_id_macos_profile-name"].to_s.strip
    return from_match unless from_match.empty?

    "match Direct #{bundle_id} macos"
  end

  # Resolves the `export_options[:provisioningProfiles]` map covering every
  # bundle identifier in the iOS archive (host app + embedded extensions).
  def resolve_provisioning_profiles(bundle_ids: IOS_BUNDLE_IDS, env: ENV)
    bundle_ids.each_with_object({}) do |bundle_id, mapping|
      mapping[bundle_id] = resolve_provisioning_profile(bundle_id: bundle_id, env: env)
    end
  end

  # Resolves the `export_options[:provisioningProfiles]` map covering every
  # bundle identifier in the macOS Developer ID archive (host app + widgets).
  def resolve_mac_provisioning_profiles(bundle_ids: MAC_BUNDLE_IDS, env: ENV)
    bundle_ids.each_with_object({}) do |bundle_id, mapping|
      mapping[bundle_id] = resolve_mac_provisioning_profile(bundle_id: bundle_id, env: env)
    end
  end

  # Returns the ordered list of Xcode targets and App Store provisioning
  # profiles that must receive manual Release signing settings during `archive_ipa`.
  def resolve_ios_signing_targets(env: ENV)
    [
      {
        target: IOS_APP_TARGET,
        bundle_id: IOS_APP_BUNDLE_ID,
        profile_name: resolve_provisioning_profile(bundle_id: IOS_APP_BUNDLE_ID, env: env)
      },
      {
        target: WIDGETS_TARGET,
        bundle_id: IOS_WIDGETS_BUNDLE_ID,
        profile_name: resolve_provisioning_profile(bundle_id: IOS_WIDGETS_BUNDLE_ID, env: env)
      }
    ]
  end

  # Returns the ordered list of Xcode targets and Developer ID provisioning
  # profiles that must receive manual Release signing settings during `archive_mac_app`.
  def resolve_mac_signing_targets(env: ENV)
    [
      {
        target: MAC_APP_TARGET,
        bundle_id: MAC_APP_BUNDLE_ID,
        profile_name: resolve_mac_provisioning_profile(bundle_id: MAC_APP_BUNDLE_ID, env: env)
      },
      {
        target: WIDGETS_TARGET,
        bundle_id: MAC_WIDGETS_BUNDLE_ID,
        profile_name: resolve_mac_provisioning_profile(bundle_id: MAC_WIDGETS_BUNDLE_ID, env: env)
      }
    ]
  end

  def mac_export_options(team_id:, provisioning_profiles:)
    raise ConfigurationError, "team_id is required for Developer ID export" if team_id.to_s.strip.empty?
    if provisioning_profiles.nil? || provisioning_profiles.empty?
      raise ConfigurationError, "provisioning_profiles mapping is required for Developer ID export"
    end

    {
      method: "developer-id",
      signingStyle: "manual",
      signingCertificate: DEVELOPER_ID_SIGN_IDENTITY,
      teamID: team_id.to_s.strip,
      provisioningProfiles: provisioning_profiles
    }
  end

  def validate_notary_timeout!(timeout)
    value = timeout.to_s.strip
    unless NOTARY_TIMEOUT_PATTERN.match?(value)
      raise ConfigurationError,
            "invalid notarization timeout #{timeout.inspect}: expected positive duration such as 30m, 1800s, or 1h"
    end

    value
  end

  def package_mac_dmg_command(
    script_path:,
    app_path:,
    output_dmg:,
    volume_name: MAC_APP_NAME,
    sign_identity: nil
  )
    {
      script_path: script_path,
      app_path: app_path,
      output_dmg: output_dmg,
      volume_name: volume_name
    }.each do |field, value|
      raise ConfigurationError, "missing required package_mac_dmg argument: #{field}" if value.to_s.strip.empty?
    end

    cmd = [
      "python3",
      script_path.to_s.strip,
      "--app",
      app_path.to_s.strip,
      "--output",
      output_dmg.to_s.strip,
      "--volume-name",
      volume_name.to_s.strip
    ]
    identity = sign_identity.to_s.strip
    cmd.concat(["--sign-identity", identity]) unless identity.empty?
    cmd
  end

  def notarytool_submit_command(archive_path:, key_path:, key_id:, issuer_id:, timeout: "30m")
    validated_timeout = validate_notary_timeout!(timeout)
    {
      archive_path: archive_path,
      key_path: key_path,
      key_id: key_id,
      issuer_id: issuer_id
    }.each do |field, value|
      raise ConfigurationError, "missing required notarytool submit argument: #{field}" if value.to_s.strip.empty?
    end

    [
      "xcrun",
      "notarytool",
      "submit",
      archive_path.to_s.strip,
      "--key",
      key_path.to_s.strip,
      "--key-id",
      key_id.to_s.strip,
      "--issuer",
      issuer_id.to_s.strip,
      "--wait",
      "--timeout",
      validated_timeout,
      "--output-format",
      "json"
    ]
  end

  def notarytool_log_command(submission_id:, key_path:, key_id:, issuer_id:)
    {
      submission_id: submission_id,
      key_path: key_path,
      key_id: key_id,
      issuer_id: issuer_id
    }.each do |field, value|
      raise ConfigurationError, "missing required notarytool log argument: #{field}" if value.to_s.strip.empty?
    end

    [
      "xcrun",
      "notarytool",
      "log",
      submission_id.to_s.strip,
      "--key",
      key_path.to_s.strip,
      "--key-id",
      key_id.to_s.strip,
      "--issuer",
      issuer_id.to_s.strip
    ]
  end

  def parse_notarytool_submit_result(json_output)
    raw = json_output.to_s.strip
    raise ConfigurationError, "empty notarytool submit output" if raw.empty?

    payload = JSON.parse(raw)
    unless payload.is_a?(Hash)
      raise ConfigurationError, "unexpected notarytool JSON payload: expected an object"
    end

    {
      id: payload["id"].to_s.strip,
      status: payload["status"].to_s.strip,
      message: payload["message"].to_s.strip
    }
  rescue JSON::ParserError => e
    raise ConfigurationError, "could not parse notarytool JSON output: #{e.message}"
  end

  def notarization_accepted?(result)
    result.is_a?(Hash) && result[:status].to_s.strip == "Accepted"
  end

  # Yields `{ key_path:, key_id:, issuer_id: }` for `xcrun notarytool`, writing
  # an ephemeral mode-0600 `.p8` file only when key content was provided in
  # memory and removing it unconditionally in `ensure`.
  def with_notarytool_credentials(api_key_params)
    raise ArgumentError, "block required" unless block_given?

    key_id = api_key_params[:key_id].to_s.strip
    issuer_id = api_key_params[:issuer_id].to_s.strip
    raise ConfigurationError, "missing key_id in API key parameters" if key_id.empty?
    raise ConfigurationError, "missing issuer_id in API key parameters" if issuer_id.empty?

    filepath = api_key_params[:key_filepath].to_s.strip
    unless filepath.empty?
      raise ConfigurationError, "API key file not found: #{filepath}" unless File.exist?(filepath)

      return yield(key_path: filepath, key_id: key_id, issuer_id: issuer_id)
    end

    raw_content = api_key_params[:key_content].to_s.strip
    raise ConfigurationError, "missing key_filepath and key_content in API key parameters" if raw_content.empty?

    pem_content =
      if api_key_params[:is_key_content_base64]
        Base64.decode64(raw_content)
      else
        raw_content
      end
    pem_content = "#{pem_content}\n" unless pem_content.end_with?("\n")

    temp_dir = Dir.mktmpdir("observe-notary-")
    File.chmod(0o700, temp_dir)
    key_path = File.join(temp_dir, "AuthKey.p8")
    File.open(key_path, File::WRONLY | File::CREAT | File::TRUNC, 0o600) do |file|
      file.write(pem_content)
    end

    yield(key_path: key_path, key_id: key_id, issuer_id: issuer_id)
  ensure
    FileUtils.rm_rf(temp_dir) if temp_dir && Dir.exist?(temp_dir)
  end

  # Validates that `project.yml`, the Mac app icon, and both macOS entitlements
  # files stay aligned with Fastlane's Developer ID signing configuration.
  def validate_mac_project_config!(app_dir:)
    errors = []

    project_yml_path = File.join(app_dir, "project.yml")
    unless File.exist?(project_yml_path)
      raise ConfigurationError, "missing XcodeGen specification at #{project_yml_path}"
    end

    icon_path = File.join(app_dir, "Resources", "Assets.xcassets", "AppIcon.appiconset", "AppIcon.png")
    errors << "missing AppIcon PNG at #{icon_path}" unless File.exist?(icon_path)

    dmg_background_path = File.join(app_dir, "Resources", "DMGBackground.png")
    errors << "missing DMGBackground PNG at #{dmg_background_path}" unless File.exist?(dmg_background_path)

    spec = YAML.safe_load(File.read(project_yml_path)) || {}
    targets = spec["targets"] || {}

    mac_app = targets[MAC_APP_TARGET]
    widgets = targets[WIDGETS_TARGET]

    if mac_app.nil?
      errors << "missing target #{MAC_APP_TARGET} in #{project_yml_path}"
    else
      mac_product_name = mac_app["productName"].to_s
      if mac_product_name != MAC_APP_NAME
        errors << "#{MAC_APP_TARGET} productName is #{mac_product_name.inspect}, expected #{MAC_APP_NAME.inspect}"
      end

      mac_setting_product_name = mac_app.dig("settings", "base", "PRODUCT_NAME").to_s
      if mac_setting_product_name != MAC_APP_NAME
        errors << "#{MAC_APP_TARGET} PRODUCT_NAME is #{mac_setting_product_name.inspect}, expected #{MAC_APP_NAME.inspect}"
      end

      mac_module_name = mac_app.dig("settings", "base", "PRODUCT_MODULE_NAME").to_s
      if mac_module_name != MAC_PRODUCT_MODULE_NAME
        errors << "#{MAC_APP_TARGET} PRODUCT_MODULE_NAME is #{mac_module_name.inspect}, expected #{MAC_PRODUCT_MODULE_NAME.inspect}"
      end

      mac_bundle_id = mac_app.dig("settings", "base", "PRODUCT_BUNDLE_IDENTIFIER").to_s
      if mac_bundle_id != MAC_APP_BUNDLE_ID
        errors << "#{MAC_APP_TARGET} PRODUCT_BUNDLE_IDENTIFIER is #{mac_bundle_id.inspect}, expected #{MAC_APP_BUNDLE_ID.inspect}"
      end

      hardened = mac_app.dig("settings", "base", "ENABLE_HARDENED_RUNTIME").to_s
      if hardened != "YES"
        errors << "#{MAC_APP_TARGET} ENABLE_HARDENED_RUNTIME must be YES (got #{hardened.inspect})"
      end

      widget_dep = (mac_app["dependencies"] || []).find { |dep| dep["target"] == WIDGETS_TARGET }
      unless widget_dep && widget_dep["embed"] == true
        errors << "#{MAC_APP_TARGET} must embed #{WIDGETS_TARGET}"
      end

      mac_entitlements_rel = mac_app.dig("settings", "base", "CODE_SIGN_ENTITLEMENTS").to_s
      mac_entitlements_path = File.join(app_dir, mac_entitlements_rel)
      if mac_entitlements_rel.empty? || !File.exist?(mac_entitlements_path)
        errors << "#{MAC_APP_TARGET} CODE_SIGN_ENTITLEMENTS file not found: #{mac_entitlements_path}"
      else
        entitlements_xml = File.read(mac_entitlements_path)
        errors << "#{mac_entitlements_rel} must enable com.apple.security.app-sandbox" unless entitlements_xml.include?("<key>com.apple.security.app-sandbox</key>")
        errors << "#{mac_entitlements_rel} must enable com.apple.security.network.client" unless entitlements_xml.include?("<key>com.apple.security.network.client</key>")
        errors << "#{mac_entitlements_rel} must declare App Group #{MAC_APP_GROUP_ID}" unless entitlements_xml.include?("<string>#{MAC_APP_GROUP_ID}</string>")
        errors << "#{mac_entitlements_rel} must declare Keychain Access Group #{MAC_KEYCHAIN_ACCESS_GROUP}" unless entitlements_xml.include?("<string>#{MAC_KEYCHAIN_ACCESS_GROUP}</string>")
      end
    end

    if widgets.nil?
      errors << "missing target #{WIDGETS_TARGET} in #{project_yml_path}"
    else
      widgets_mac_bundle_id = widgets.dig("settings", "base", "PRODUCT_BUNDLE_IDENTIFIER[sdk=macosx*]").to_s
      if widgets_mac_bundle_id != MAC_WIDGETS_BUNDLE_ID
        errors << "#{WIDGETS_TARGET} macOS PRODUCT_BUNDLE_IDENTIFIER is #{widgets_mac_bundle_id.inspect}, expected #{MAC_WIDGETS_BUNDLE_ID.inspect}"
      end

      widgets_hardened = widgets.dig("settings", "base", "ENABLE_HARDENED_RUNTIME[sdk=macosx*]").to_s
      if widgets_hardened != "YES"
        errors << "#{WIDGETS_TARGET} ENABLE_HARDENED_RUNTIME[sdk=macosx*] must be YES (got #{widgets_hardened.inspect})"
      end

      widgets_entitlements_rel = widgets.dig("settings", "base", "CODE_SIGN_ENTITLEMENTS[sdk=macosx*]").to_s
      widgets_entitlements_path = File.join(app_dir, widgets_entitlements_rel)
      if widgets_entitlements_rel.empty? || !File.exist?(widgets_entitlements_path)
        errors << "#{WIDGETS_TARGET} macOS CODE_SIGN_ENTITLEMENTS file not found: #{widgets_entitlements_path}"
      else
        entitlements_xml = File.read(widgets_entitlements_path)
        errors << "#{widgets_entitlements_rel} must enable com.apple.security.app-sandbox" unless entitlements_xml.include?("<key>com.apple.security.app-sandbox</key>")
        errors << "#{widgets_entitlements_rel} must declare App Group #{MAC_APP_GROUP_ID}" unless entitlements_xml.include?("<string>#{MAC_APP_GROUP_ID}</string>")
      end
    end

    unless errors.empty?
      raise ConfigurationError, "macOS project configuration validation failed:\n  - #{errors.join("\n  - ")}"
    end

    true
  end

  # Builds the upload_to_testflight (pilot) options hash for internal-only
  # TestFlight distribution. Deliberately omits `groups` and `changelog` and
  # disables external distribution so builds stay internal and uploads return
  # immediately without blocking macOS runners on Apple processing.
  def upload_to_testflight_options(ipa_path:, app_identifier:)
    {
      ipa: ipa_path,
      app_identifier: app_identifier,
      skip_waiting_for_build_processing: true,
      distribute_external: false,
      notify_external_testers: false
    }
  end

  def pem_key_content?(value)
    PEM_HEADER_PATTERN.match?(value.to_s)
  end

  def require_env(env, key)
    value = env[key].to_s.strip
    raise ConfigurationError, "missing required environment variable #{key}" if value.empty?

    value
  end
end
