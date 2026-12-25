# frozen_string_literal: true

# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

require "base64"
require "tmpdir"
require_relative "release_helpers"

# Use minitest when present, with a zero-dependency stdlib fallback so tests
# run cleanly under Ruby 4.0+ and Homebrew Fastlane's isolated GEM_HOME.
begin
  require "minitest/autorun"
  TEST_BASE_CLASS = Minitest::Test
rescue LoadError
  module FallbackTest
    class AssertionError < StandardError; end

    class Test
      def self.inherited(subclass)
        (@subclasses ||= []) << subclass
      end

      def self.run_all!
        runs = 0
        failures = []
        (@subclasses || []).each do |klass|
          klass.instance_methods(false).grep(/\Atest_/).sort.each do |method_name|
            runs += 1
            begin
              klass.new.public_send(method_name)
              print "."
            rescue StandardError => e
              failures << ["#{klass}##{method_name}", e]
              print "F"
            end
          end
        end
        puts "\n#{runs} runs, #{failures.length} failures"
        failures.each do |name, err|
          warn "FAIL #{name}: #{err.class}: #{err.message}"
        end
        exit(failures.empty? ? 0 : 1)
      end

      def assert_equal(expected, actual, msg = nil)
        raise AssertionError, (msg || "expected #{expected.inspect}, got #{actual.inspect}") unless expected == actual
      end

      def assert_includes(collection, item, msg = nil)
        raise AssertionError, (msg || "expected #{collection.inspect} to include #{item.inspect}") unless collection.include?(item)
      end

      def refute(condition, msg = nil)
        raise AssertionError, (msg || "expected falsey value") if condition
      end

      def assert_raises(error_class)
        yield
        raise AssertionError, "expected #{error_class} to be raised, but nothing was raised"
      rescue error_class => e
        e
      end
    end
  end

  TEST_BASE_CLASS = FallbackTest::Test
  at_exit { FallbackTest::Test.run_all! if $!.nil? }
end

class ObserveFastlaneReleaseHelpersTest < TEST_BASE_CLASS
  BUNDLE_ID = "games.cafecito.platform.observe"
  MAC_BUNDLE_ID = "games.cafecito.platform.observe.mac"

  def test_sdk_floors_match_xcode_27
    assert_equal Gem::Version.new("27.0"), ObserveFastlane::MIN_IOS_SDK_VERSION
    assert_equal Gem::Version.new("27.0"), ObserveFastlane::MIN_MACOS_SDK_VERSION
    assert_equal Gem::Version.new("27.0"), ObserveFastlane.min_sdk_version("iphoneos")
    assert_equal Gem::Version.new("27.0"), ObserveFastlane.min_sdk_version("macosx")
    assert_raises(ArgumentError) { ObserveFastlane.min_sdk_version("watchos") }
  end

  def test_accepts_minimum_and_newer_ios_sdks
    assert_equal Gem::Version.new("27.0"), ObserveFastlane.validate_ios_sdk!(
      sdk_version: "27.0\n",
      xcode_path: "/Applications/Xcode_27.0.app/Contents/Developer"
    )
    assert_equal Gem::Version.new("27.2"), ObserveFastlane.validate_ios_sdk!(
      sdk_version: "27.2",
      xcode_path: "/Applications/Xcode_27.2.app/Contents/Developer"
    )
  end

  def test_rejects_outdated_or_malformed_ios_sdk
    err = assert_raises(ObserveFastlane::UnsupportedIOSSDKError) do
      ObserveFastlane.validate_ios_sdk!(
        sdk_version: "26.2",
        xcode_path: "/Applications/Xcode_26.app/Contents/Developer"
      )
    end
    assert_includes err.message, "26.2"
    assert_includes err.message, "27.0"
    assert_includes err.message, "/Applications/Xcode_26.app/Contents/Developer"

    assert_raises(ArgumentError) do
      ObserveFastlane.validate_ios_sdk!(sdk_version: "", xcode_path: "/Applications/Xcode.app/Contents/Developer")
    end
    assert_raises(ArgumentError) do
      ObserveFastlane.validate_ios_sdk!(sdk_version: "not-a-sdk", xcode_path: "/Applications/Xcode.app/Contents/Developer")
    end
  end

  def test_accepts_minimum_and_newer_macos_sdks_and_rejects_outdated
    assert_equal Gem::Version.new("27.0"), ObserveFastlane.validate_macos_sdk!(
      sdk_version: "27.0\n",
      xcode_path: "/Applications/Xcode_27.0.app/Contents/Developer"
    )
    assert_equal Gem::Version.new("27.3"), ObserveFastlane.validate_macos_sdk!(
      sdk_version: "27.3",
      xcode_path: "/Applications/Xcode.app/Contents/Developer"
    )

    err = assert_raises(ObserveFastlane::UnsupportedMacOSSDKError) do
      ObserveFastlane.validate_macos_sdk!(
        sdk_version: "26.4",
        xcode_path: "/Applications/Xcode_26.app/Contents/Developer"
      )
    end
    assert_includes err.message, "26.4"
    assert_includes err.message, "27.0"
    assert_includes err.message, "/Applications/Xcode_26.app/Contents/Developer"

    assert_raises(ArgumentError) do
      ObserveFastlane.validate_macos_sdk!(sdk_version: "", xcode_path: "/Applications/Xcode.app/Contents/Developer")
    end
    assert_raises(ArgumentError) do
      ObserveFastlane.validate_macos_sdk!(sdk_version: "bad", xcode_path: "/Applications/Xcode.app/Contents/Developer")
    end
  end

  def test_resolve_marketing_version_strips_v_prefix_and_reads_project_yml
    project_yml = File.expand_path("../App/project.yml", __dir__)

    assert_equal "0.1.0", ObserveFastlane.resolve_marketing_version(env: {}, project_yml_path: project_yml)
    assert_equal "1.4.2", ObserveFastlane.resolve_marketing_version(env: { "VERSION" => "v1.4.2" }, project_yml_path: project_yml)
    assert_equal "2.0.0", ObserveFastlane.resolve_marketing_version(explicit: "v2.0.0", env: { "VERSION" => "1.0.0" }, project_yml_path: project_yml)

    assert_raises(ObserveFastlane::ConfigurationError) do
      ObserveFastlane.resolve_marketing_version(explicit: "v0.1.0-rc1", env: {}, project_yml_path: project_yml)
    end
  end

  def test_next_build_number_falls_back_to_one_and_increments_monotonic
    assert_equal "1", ObserveFastlane.next_build_number(env: {}, latest_testflight_build: nil)
    assert_equal "1", ObserveFastlane.next_build_number(env: {}, latest_testflight_build: 0)
    assert_equal "42", ObserveFastlane.next_build_number(env: {}, latest_testflight_build: 41)
    assert_equal "99", ObserveFastlane.next_build_number(env: { "BUILD_NUMBER" => "99" }, latest_testflight_build: 41)
    assert_equal "7", ObserveFastlane.next_build_number(explicit: "7", env: { "BUILD_NUMBER" => "99" }, latest_testflight_build: 41)

    assert_raises(ObserveFastlane::ConfigurationError) do
      ObserveFastlane.next_build_number(explicit: "0", env: {}, latest_testflight_build: 1)
    end
    assert_raises(ObserveFastlane::ConfigurationError) do
      ObserveFastlane.next_build_number(env: { "BUILD_NUMBER" => "abc" }, latest_testflight_build: 1)
    end
  end

  def test_resolve_api_key_params_supports_json_p8_and_content
    Dir.mktmpdir do |dir|
      pem = "-----BEGIN PRIVATE KEY-----\nraw\n-----END PRIVATE KEY-----"
      ec_pem = "-----BEGIN EC PRIVATE KEY-----\necraw\n-----END EC PRIVATE KEY-----"
      json_pem_path = File.join(dir, "api_key.json")
      json_ec_pem_path = File.join(dir, "api_key_ec.json")
      json_b64_path = File.join(dir, "api_key_b64.json")
      json_bad_path = File.join(dir, "bad.json")
      json_missing_path = File.join(dir, "missing.json")
      p8_path = File.join(dir, "AuthKey_TEST123456.p8")

      File.write(
        json_pem_path,
        JSON.generate(
          {
            "key_id" => "JSONKEY123",
            "issuer_id" => "json-issuer-uuid",
            "key" => pem,
            "in_house" => false,
            "duration" => 1200
          }
        )
      )
      File.write(
        json_ec_pem_path,
        JSON.generate(
          {
            "key_id" => "JSONEC789",
            "issuer_id" => "json-ec-issuer-uuid",
            "key" => ec_pem
          }
        )
      )
      File.write(
        json_b64_path,
        JSON.generate(
          {
            "key_id" => "JSONKEY456",
            "issuer_id" => "json-issuer-uuid-2",
            "key" => "YmFzZTY0a2V5"
          }
        )
      )
      File.write(json_bad_path, "{not-json")
      File.write(json_missing_path, JSON.generate({ "key_id" => "ONLYID" }))
      File.write(p8_path, "#{pem}\n")

      assert_equal(
        {
          key_id: "JSONKEY123",
          issuer_id: "json-issuer-uuid",
          key_content: pem,
          is_key_content_base64: false,
          in_house: false,
          duration: 1200
        },
        ObserveFastlane.resolve_api_key_params(
          env: { "APP_STORE_CONNECT_API_KEY_PATH" => json_pem_path },
          ios_dir: dir
        )
      )

      assert_equal(
        {
          key_id: "JSONEC789",
          issuer_id: "json-ec-issuer-uuid",
          key_content: ec_pem,
          is_key_content_base64: false
        },
        ObserveFastlane.resolve_api_key_params(
          env: { "APP_STORE_CONNECT_API_KEY_PATH" => json_ec_pem_path },
          ios_dir: dir
        )
      )

      assert_equal(
        {
          key_id: "JSONKEY456",
          issuer_id: "json-issuer-uuid-2",
          key_content: "YmFzZTY0a2V5",
          is_key_content_base64: true
        },
        ObserveFastlane.resolve_api_key_params(
          env: { "APP_STORE_CONNECT_API_KEY_PATH" => json_b64_path },
          ios_dir: dir
        )
      )

      assert_raises(ObserveFastlane::ConfigurationError) do
        ObserveFastlane.resolve_api_key_params(
          env: { "APP_STORE_CONNECT_API_KEY_PATH" => json_bad_path },
          ios_dir: dir
        )
      end

      err = assert_raises(ObserveFastlane::ConfigurationError) do
        ObserveFastlane.resolve_api_key_params(
          env: { "APP_STORE_CONNECT_API_KEY_PATH" => json_missing_path },
          ios_dir: dir
        )
      end
      assert_includes err.message, "issuer_id"
      assert_includes err.message, "key"

      assert_equal(
        {
          key_id: "TEST123456",
          issuer_id: "issuer-uuid",
          key_filepath: p8_path
        },
        ObserveFastlane.resolve_api_key_params(
          env: {
            "APP_STORE_CONNECT_API_KEY_PATH" => p8_path,
            "APP_STORE_CONNECT_API_KEY_ID" => "TEST123456",
            "APP_STORE_CONNECT_API_KEY_ISSUER_ID" => "issuer-uuid"
          },
          ios_dir: dir
        )
      )

      assert_equal(
        {
          key_id: "TEST123456",
          issuer_id: "issuer-uuid",
          key_content: "YmFzZTY0a2V5",
          is_key_content_base64: true
        },
        ObserveFastlane.resolve_api_key_params(
          env: {
            "APP_STORE_CONNECT_API_KEY_ID" => "TEST123456",
            "APP_STORE_CONNECT_API_KEY_ISSUER_ID" => "issuer-uuid",
            "APP_STORE_CONNECT_API_KEY_CONTENT" => "YmFzZTY0a2V5"
          },
          ios_dir: dir
        )
      )

      assert_equal(
        {
          key_id: "TEST123456",
          issuer_id: "issuer-uuid",
          key_content: pem,
          is_key_content_base64: false
        },
        ObserveFastlane.resolve_api_key_params(
          env: {
            "APP_STORE_CONNECT_API_KEY_ID" => "TEST123456",
            "APP_STORE_CONNECT_API_KEY_ISSUER_ID" => "issuer-uuid",
            "APP_STORE_CONNECT_API_KEY_CONTENT" => pem
          },
          ios_dir: dir
        )
      )

      assert_equal(
        {
          key_id: "TEST123456",
          issuer_id: "issuer-uuid",
          key_content: ec_pem,
          is_key_content_base64: false
        },
        ObserveFastlane.resolve_api_key_params(
          env: {
            "APP_STORE_CONNECT_API_KEY_ID" => "TEST123456",
            "APP_STORE_CONNECT_API_KEY_ISSUER_ID" => "issuer-uuid",
            "APP_STORE_CONNECT_API_KEY_CONTENT" => ec_pem
          },
          ios_dir: dir
        )
      )

      assert_raises(ObserveFastlane::ConfigurationError) do
        ObserveFastlane.resolve_api_key_params(env: {}, ios_dir: dir)
      end

      refute ObserveFastlane.api_key_env_configured?(env: {})
      assert_equal true, ObserveFastlane.api_key_env_configured?(env: { "APP_STORE_CONNECT_API_KEY_ID" => "X" })
    end
  end

  def test_resolve_team_id_and_provisioning_profile
    assert_equal "TEAM123456", ObserveFastlane.resolve_team_id(
      bundle_id: BUNDLE_ID,
      env: { "APPLE_TEAM_ID" => "TEAM123456" }
    )
    assert_equal "MATCHTEAM1", ObserveFastlane.resolve_team_id(
      bundle_id: BUNDLE_ID,
      env: { "sigh_#{BUNDLE_ID}_appstore_team-id" => "MATCHTEAM1" }
    )
    assert_raises(ObserveFastlane::ConfigurationError) do
      ObserveFastlane.resolve_team_id(bundle_id: BUNDLE_ID, env: {})
    end

    assert_equal "match AppStore #{BUNDLE_ID}", ObserveFastlane.resolve_provisioning_profile(
      bundle_id: BUNDLE_ID,
      env: {}
    )
    assert_equal "Custom Match Profile", ObserveFastlane.resolve_provisioning_profile(
      bundle_id: BUNDLE_ID,
      env: { "sigh_#{BUNDLE_ID}_appstore_profile-name" => "Custom Match Profile" }
    )
  end

  def test_resolve_mac_team_id_profiles_signing_targets_and_export_options
    assert_equal "TEAM123456", ObserveFastlane.resolve_mac_team_id(
      bundle_id: MAC_BUNDLE_ID,
      env: { "APPLE_TEAM_ID" => "TEAM123456" }
    )
    assert_equal "MACTEAM999", ObserveFastlane.resolve_mac_team_id(
      bundle_id: MAC_BUNDLE_ID,
      env: { "sigh_#{MAC_BUNDLE_ID}_developer_id_macos_team-id" => "MACTEAM999" }
    )
    assert_raises(ObserveFastlane::ConfigurationError) do
      ObserveFastlane.resolve_mac_team_id(bundle_id: MAC_BUNDLE_ID, env: {})
    end

    assert_equal(
      {
        "games.cafecito.platform.observe.mac" => "match Direct games.cafecito.platform.observe.mac macos",
        "games.cafecito.platform.observe.mac.widgets" => "match Direct games.cafecito.platform.observe.mac.widgets macos"
      },
      ObserveFastlane.resolve_mac_provisioning_profiles(env: {})
    )

    custom_env = {
      "sigh_games.cafecito.platform.observe.mac_developer_id_macos_profile-name" => "Mac App Direct Profile",
      "sigh_games.cafecito.platform.observe.mac.widgets_developer_id_macos_profile-name" => "Mac Widgets Direct Profile"
    }
    profiles = ObserveFastlane.resolve_mac_provisioning_profiles(env: custom_env)
    assert_equal(
      {
        "games.cafecito.platform.observe.mac" => "Mac App Direct Profile",
        "games.cafecito.platform.observe.mac.widgets" => "Mac Widgets Direct Profile"
      },
      profiles
    )

    assert_equal(
      [
        {
          target: "ObserveMacApp",
          bundle_id: "games.cafecito.platform.observe.mac",
          profile_name: "Mac App Direct Profile"
        },
        {
          target: "ObserveWidgets",
          bundle_id: "games.cafecito.platform.observe.mac.widgets",
          profile_name: "Mac Widgets Direct Profile"
        }
      ],
      ObserveFastlane.resolve_mac_signing_targets(env: custom_env)
    )

    export_opts = ObserveFastlane.mac_export_options(team_id: "TEAM123456", provisioning_profiles: profiles)
    assert_equal(
      {
        method: "developer-id",
        signingStyle: "manual",
        signingCertificate: "Developer ID Application",
        teamID: "TEAM123456",
        provisioningProfiles: profiles
      },
      export_opts
    )
  end

  def test_notarytool_command_builders_result_parser_and_ephemeral_key_file
    submit_cmd = ObserveFastlane.notarytool_submit_command(
      archive_path: "/tmp/Observe.dmg",
      key_path: "/tmp/AuthKey.p8",
      key_id: "KEY1234567",
      issuer_id: "issuer-uuid-1234",
      timeout: "45m"
    )
    assert_equal(
      [
        "xcrun", "notarytool", "submit", "/tmp/Observe.dmg",
        "--key", "/tmp/AuthKey.p8",
        "--key-id", "KEY1234567",
        "--issuer", "issuer-uuid-1234",
        "--wait", "--timeout", "45m",
        "--output-format", "json"
      ],
      submit_cmd
    )

    log_cmd = ObserveFastlane.notarytool_log_command(
      submission_id: "sub-uuid-999",
      key_path: "/tmp/AuthKey.p8",
      key_id: "KEY1234567",
      issuer_id: "issuer-uuid-1234"
    )
    assert_equal(
      [
        "xcrun", "notarytool", "log", "sub-uuid-999",
        "--key", "/tmp/AuthKey.p8",
        "--key-id", "KEY1234567",
        "--issuer", "issuer-uuid-1234"
      ],
      log_cmd
    )

    assert_raises(ObserveFastlane::ConfigurationError) do
      ObserveFastlane.notarytool_submit_command(
        archive_path: "/tmp/Observe.dmg",
        key_path: "/tmp/AuthKey.p8",
        key_id: "KEY123",
        issuer_id: "issuer",
        timeout: "0m"
      )
    end

    accepted = ObserveFastlane.parse_notarytool_submit_result(
      '{"id":"sub-1","status":"Accepted","message":"Successfully received submission info"}'
    )
    assert_equal({ id: "sub-1", status: "Accepted", message: "Successfully received submission info" }, accepted)
    assert_equal true, ObserveFastlane.notarization_accepted?(accepted)

    rejected = ObserveFastlane.parse_notarytool_submit_result(
      '{"id":"sub-2","status":"Invalid","message":"Processing complete"}'
    )
    refute ObserveFastlane.notarization_accepted?(rejected)
    assert_equal "sub-2", rejected[:id]

    assert_raises(ObserveFastlane::ConfigurationError) do
      ObserveFastlane.parse_notarytool_submit_result("not-json")
    end

    pem = "-----BEGIN PRIVATE KEY-----\nnotary-test\n-----END PRIVATE KEY-----\n"
    encoded = Base64.strict_encode64(pem)
    ephemeral_path = nil
    ObserveFastlane.with_notarytool_credentials(
      key_id: "KEY1234567",
      issuer_id: "issuer-uuid-1234",
      key_content: encoded,
      is_key_content_base64: true
    ) do |creds|
      ephemeral_path = creds[:key_path]
      assert_equal "KEY1234567", creds[:key_id]
      assert_equal "issuer-uuid-1234", creds[:issuer_id]
      assert_equal pem, File.read(ephemeral_path)
      assert_equal 0o600, File.stat(ephemeral_path).mode & 0o777
    end
    refute File.exist?(ephemeral_path), "ephemeral notary key must be cleaned up after block returns"
  end

  def test_validate_mac_project_config_accepts_repo_and_rejects_drift
    app_dir = File.expand_path("../App", __dir__)
    assert_equal true, ObserveFastlane.validate_mac_project_config!(app_dir: app_dir)

    Dir.mktmpdir do |dir|
      File.write(File.join(dir, "project.yml"), YAML.dump({ "targets" => {} }))
      err = assert_raises(ObserveFastlane::ConfigurationError) do
        ObserveFastlane.validate_mac_project_config!(app_dir: dir)
      end
      assert_includes err.message, "missing AppIcon PNG"
      assert_includes err.message, "missing DMGBackground PNG"
      assert_includes err.message, "missing target ObserveMacApp"
      assert_includes err.message, "missing target ObserveWidgets"
    end
  end

  def test_package_mac_dmg_command_builds_signed_and_unsigned_invocations
    unsigned_cmd = ObserveFastlane.package_mac_dmg_command(
      script_path: "/repo/app/scripts/package-mac-dmg.py",
      app_path: "/repo/app/.build/fastlane/Observe.app",
      output_dmg: "/repo/app/.build/fastlane/Observe-0.19.0.dmg"
    )
    assert_equal(
      [
        "python3",
        "/repo/app/scripts/package-mac-dmg.py",
        "--app", "/repo/app/.build/fastlane/Observe.app",
        "--output", "/repo/app/.build/fastlane/Observe-0.19.0.dmg",
        "--volume-name", "Observe"
      ],
      unsigned_cmd
    )

    signed_cmd = ObserveFastlane.package_mac_dmg_command(
      script_path: "/repo/app/scripts/package-mac-dmg.py",
      app_path: "/repo/app/.build/fastlane/Observe.app",
      output_dmg: "/repo/app/.build/fastlane/Observe-0.19.0.dmg",
      sign_identity: "Developer ID Application"
    )
    assert_equal(
      unsigned_cmd + ["--sign-identity", "Developer ID Application"],
      signed_cmd
    )

    assert_raises(ObserveFastlane::ConfigurationError) do
      ObserveFastlane.package_mac_dmg_command(
        script_path: "",
        app_path: "/tmp/Observe.app",
        output_dmg: "/tmp/Observe.dmg"
      )
    end
  end

  def test_upload_to_testflight_options_enforces_internal_only_distribution
    opts = ObserveFastlane.upload_to_testflight_options(
      ipa_path: "/tmp/ObserveApp.ipa",
      app_identifier: BUNDLE_ID
    )

    assert_equal "/tmp/ObserveApp.ipa", opts[:ipa]
    assert_equal BUNDLE_ID, opts[:app_identifier]
    assert_equal true, opts[:skip_waiting_for_build_processing]
    assert_equal false, opts[:distribute_external]
    assert_equal false, opts[:notify_external_testers]
    refute opts.key?(:groups), "internal-only uploads must never specify external TestFlight groups"
    refute opts.key?(:changelog), "changelog forces pilot to block waiting on Apple processing"
  end

  def test_resolve_provisioning_profiles_and_signing_targets_include_observe_widgets
    expected_ios_ids = [
      "games.cafecito.platform.observe",
      "games.cafecito.platform.observe.widgets"
    ]
    expected_mac_ids = [
      "games.cafecito.platform.observe.mac",
      "games.cafecito.platform.observe.mac.widgets"
    ]

    assert_equal expected_ios_ids, ObserveFastlane::IOS_BUNDLE_IDS
    assert_equal expected_mac_ids, ObserveFastlane::MAC_BUNDLE_IDS
    assert_equal "group.games.cafecito.platform.observe", ObserveFastlane::APP_GROUP_BASE_ID

    default_profiles = ObserveFastlane.resolve_provisioning_profiles(env: {})
    assert_equal(
      {
        "games.cafecito.platform.observe" => "match AppStore games.cafecito.platform.observe",
        "games.cafecito.platform.observe.widgets" => "match AppStore games.cafecito.platform.observe.widgets"
      },
      default_profiles
    )

    custom_env = {
      "sigh_games.cafecito.platform.observe_appstore_profile-name" => "Observe App Profile",
      "sigh_games.cafecito.platform.observe.widgets_appstore_profile-name" => "Observe Widgets Profile"
    }
    assert_equal(
      {
        "games.cafecito.platform.observe" => "Observe App Profile",
        "games.cafecito.platform.observe.widgets" => "Observe Widgets Profile"
      },
      ObserveFastlane.resolve_provisioning_profiles(env: custom_env)
    )

    targets = ObserveFastlane.resolve_ios_signing_targets(env: custom_env)
    assert_equal(
      [
        {
          target: "ObserveApp",
          bundle_id: "games.cafecito.platform.observe",
          profile_name: "Observe App Profile"
        },
        {
          target: "ObserveWidgets",
          bundle_id: "games.cafecito.platform.observe.widgets",
          profile_name: "Observe Widgets Profile"
        }
      ],
      targets
    )
  end

  def test_project_yml_matches_fastlane_targets_embedding_and_live_activities
    project_yml = File.expand_path("../App/project.yml", __dir__)
    spec = YAML.safe_load(File.read(project_yml))
    targets = spec.fetch("targets")

    ios_app = targets.fetch("ObserveApp")
    mac_app = targets.fetch("ObserveMacApp")
    widgets = targets.fetch("ObserveWidgets")

    assert_equal ObserveFastlane::IOS_APP_BUNDLE_ID, ios_app.dig("settings", "base", "PRODUCT_BUNDLE_IDENTIFIER")
    assert_equal ObserveFastlane::MAC_APP_BUNDLE_ID, mac_app.dig("settings", "base", "PRODUCT_BUNDLE_IDENTIFIER")
    assert_equal ObserveFastlane::MAC_APP_NAME, mac_app["productName"]
    assert_equal ObserveFastlane::MAC_APP_NAME, mac_app.dig("settings", "base", "PRODUCT_NAME")
    assert_equal ObserveFastlane::MAC_PRODUCT_MODULE_NAME, mac_app.dig("settings", "base", "PRODUCT_MODULE_NAME")
    assert_equal ObserveFastlane::IOS_WIDGETS_BUNDLE_ID, widgets.dig("settings", "base", "PRODUCT_BUNDLE_IDENTIFIER")
    assert_equal(
      ObserveFastlane::MAC_WIDGETS_BUNDLE_ID,
      widgets.dig("settings", "base", "PRODUCT_BUNDLE_IDENTIFIER[sdk=macosx*]")
    )

    assert_equal true, ios_app.dig("info", "properties", "NSSupportsLiveActivities")
    assert_equal true, mac_app.dig("info", "properties", "NSSupportsLiveActivities")

    ios_widget_dep = ios_app.fetch("dependencies").find { |dep| dep["target"] == "ObserveWidgets" }
    mac_widget_dep = mac_app.fetch("dependencies").find { |dep| dep["target"] == "ObserveWidgets" }
    assert_equal true, ios_widget_dep && ios_widget_dep["embed"]
    assert_equal true, mac_widget_dep && mac_widget_dep["embed"]

    widget_products = widgets.fetch("dependencies").map { |dep| dep["product"] }
    assert_equal ["ObserveUI"], widget_products
    assert_equal "26.0", mac_app.fetch("deploymentTarget")
  end

  def test_fastfile_never_stores_api_key_params_in_lane_context
    fastfile = File.read(File.expand_path("Fastfile", __dir__))
    refute fastfile.include?("lane_context[:OBSERVE_API_KEY_PARAMS]"),
           "Fastfile must not store API key parameters in lane_context (printed verbatim on Fastlane failures)"
  end
end
