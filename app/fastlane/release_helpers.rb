# frozen_string_literal: true

# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

require "json"
require "rubygems"
require "yaml"

module ObserveFastlane
  class ConfigurationError < StandardError; end
  class UnsupportedIOSSDKError < StandardError; end

  # Apple requires iOS 26 SDK (Xcode 26+) for App Store Connect uploads.
  # This is a floor, not a pin: newer SDKs are accepted automatically.
  MIN_IOS_SDK_VERSION = Gem::Version.new("26.0")

  IOS_APP_TARGET = "ObserveApp"
  MAC_APP_TARGET = "ObserveMacApp"
  WIDGETS_TARGET = "ObserveWidgets"

  IOS_APP_BUNDLE_ID = "games.cafecito.platform.observe"
  IOS_WIDGETS_BUNDLE_ID = "games.cafecito.platform.observe.widgets"
  IOS_BUNDLE_IDS = [IOS_APP_BUNDLE_ID, IOS_WIDGETS_BUNDLE_ID].freeze

  MAC_APP_BUNDLE_ID = "games.cafecito.platform.observe.mac"
  MAC_WIDGETS_BUNDLE_ID = "games.cafecito.platform.observe.mac.widgets"
  MAC_BUNDLE_IDS = [MAC_APP_BUNDLE_ID, MAC_WIDGETS_BUNDLE_ID].freeze

  APP_GROUP_BASE_ID = "group.games.cafecito.platform.observe"

  MARKETING_VERSION_PATTERN = /\A\d+(?:\.\d+){1,2}\z/.freeze
  BUILD_NUMBER_PATTERN = /\A[1-9]\d*\z/.freeze
  PEM_HEADER_PATTERN = /-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----/.freeze

  module_function

  def parse_ios_sdk_version(value)
    text = value.to_s.strip
    raise ArgumentError, "could not parse iPhoneOS SDK version: #{value.inspect}" if text.empty?

    Gem::Version.new(text)
  rescue ArgumentError
    raise ArgumentError, "could not parse iPhoneOS SDK version: #{value.inspect}"
  end

  def validate_ios_sdk!(sdk_version:, xcode_path:, minimum: MIN_IOS_SDK_VERSION)
    parsed = parse_ios_sdk_version(sdk_version)
    return parsed if parsed >= minimum

    raise UnsupportedIOSSDKError,
          "selected iOS SDK is too old: Xcode at #{xcode_path} provides " \
          "iPhoneOS SDK #{sdk_version.to_s.strip}, but App Store Connect " \
          "requires iOS #{minimum} SDK or later. Select Xcode #{minimum.segments.first} or newer " \
          "before archiving/uploading."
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

  def resolve_provisioning_profile(bundle_id:, env: ENV)
    from_match = env["sigh_#{bundle_id}_appstore_profile-name"].to_s.strip
    return from_match unless from_match.empty?

    "match AppStore #{bundle_id}"
  end

  # Resolves the `export_options[:provisioningProfiles]` map covering every
  # bundle identifier in the iOS archive (host app + embedded extensions).
  def resolve_provisioning_profiles(bundle_ids: IOS_BUNDLE_IDS, env: ENV)
    bundle_ids.each_with_object({}) do |bundle_id, mapping|
      mapping[bundle_id] = resolve_provisioning_profile(bundle_id: bundle_id, env: env)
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
