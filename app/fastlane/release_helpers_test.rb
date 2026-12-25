# frozen_string_literal: true

# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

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

  def test_accepts_minimum_and_newer_ios_sdks
    assert_equal Gem::Version.new("26.0"), ObserveFastlane.validate_ios_sdk!(
      sdk_version: "26.0\n",
      xcode_path: "/Applications/Xcode_26.app/Contents/Developer"
    )
    assert_equal Gem::Version.new("27.1"), ObserveFastlane.validate_ios_sdk!(
      sdk_version: "27.1",
      xcode_path: "/Applications/Xcode_27.app/Contents/Developer"
    )
  end

  def test_rejects_outdated_or_malformed_ios_sdk
    err = assert_raises(ObserveFastlane::UnsupportedIOSSDKError) do
      ObserveFastlane.validate_ios_sdk!(
        sdk_version: "18.5",
        xcode_path: "/Applications/Xcode_16.app/Contents/Developer"
      )
    end
    assert_includes err.message, "18.5"
    assert_includes err.message, "/Applications/Xcode_16.app/Contents/Developer"

    assert_raises(ArgumentError) do
      ObserveFastlane.validate_ios_sdk!(sdk_version: "", xcode_path: "/Applications/Xcode.app/Contents/Developer")
    end
    assert_raises(ArgumentError) do
      ObserveFastlane.validate_ios_sdk!(sdk_version: "not-a-sdk", xcode_path: "/Applications/Xcode.app/Contents/Developer")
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
end
