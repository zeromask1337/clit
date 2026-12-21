# Offline release fixtures and tap API. Never use a developer's GitHub credentials.
require "minitest/autorun"
require "tmpdir"
require_relative "homebrew"

class HomebrewTest < Minitest::Test
  def test_signed_assets
    Dir.mktmpdir do |dir|
      assert system("sh", "scripts/test-signing-fixture.sh", dir)
      key = OpenSSL::PKey::RSA.new(File.read("#{dir}/key"))
      render = ->(tag = "v1.1.0") { verified_formula(tag, dir, installer: "#{dir}/install.sh") }
      sums = "#{dir}/SHA256SUMS"
      targets = %w[darwin_amd64 darwin_arm64 linux_amd64 linux_arm64]
      entries = targets.map do |target|
        name = "clit_v1.1.0_#{target}.tar.gz"
        File.write("#{dir}/#{name}", target)
        "#{Digest::SHA256.hexdigest(target)}  #{name}\n"
      end
      sign = lambda do |manifest|
        File.write(sums, manifest)
        File.binwrite("#{sums}.sig", key.sign("SHA256", manifest))
      end
      sign.call(entries.join)
      formula = render.call
      assert_equal 4, formula.scan(/^ +url /).size
      entries.each do |entry|
        digest, name = entry.split
        url = "https://github.com/zeromask1337/clit/releases/download/v1.1.0/#{name}"
        assert_includes formula, "url \"#{url}\"\n      sha256 \"#{digest}\""
      end
      assert_includes formula, 'bin.install "clit"'
      assert_includes formula, '(share/"clit").install "skills", "docs"'
      File.write("#{dir}/clit.rb", formula)
      assert system("ruby", "-c", "#{dir}/clit.rb")

      %w[v1.1.0-rc.1 v1.01.0 ../v1.1.0].each { |tag| assert_raises(RuntimeError) { render.call(tag) } }
      assert_raises(Errno::ENOENT) { render.call("v1.1.1") }
      assert_raises(RuntimeError) { verified_formula("v1.1.0", dir) } # Wrong pin
      File.write(sums, "changed")
      assert_match(/signature/, assert_raises(RuntimeError) { render.call }.message)
      [entries.drop(1), entries + [entries.first], entries.map { |e| e.sub("v1.1.0", "v1.2.0") }].each do |bad|
        sign.call(bad.join)
        assert_match(/Archives/, assert_raises(RuntimeError) { render.call }.message)
      end
      sign.call(entries.join)
      File.write("#{dir}/clit_v1.1.0_linux_amd64.tar.gz", "changed")
      assert_match(/Archives/, assert_raises(RuntimeError) { render.call }.message)
      File.open("#{sums}.sig", "ab") { |file| file.write("x") }
      assert_match(/signature/, assert_raises(RuntimeError) { render.call }.message)
      File.delete("#{sums}.sig")
      assert_raises(Errno::ENOENT) { render.call }
    end
  end

  def test_missing_credential
    [nil, "", " "].each do |token|
      assert_match(/HOMEBREW_TAP_TOKEN/, assert_raises(RuntimeError) { Tap.new(token) }.message)
    end
  end

  def test_retry
    tap = FakeTap.new
    tap.fail_pr = true
    assert_raises(IOError) { tap.propose("v1.1.0", "new") }
    assert_equal "new", tap.pending
    assert_equal %w[git/refs contents/Formula/clit.rb pulls], tap.writes.map(&:first)
    assert_equal({ ref: "refs/heads/clit-v1.1.0", sha: "base" }, tap.writes[0].last)
    assert_equal "clit-v1.1.0", tap.writes[1].last[:branch]
    assert_equal "blob", tap.writes[1].last[:sha]
    tap.fail_pr = false
    tap.writes.clear
    2.times { assert_equal "pr-url", tap.propose("v1.1.0", "new") }
    assert_equal ["pulls"], tap.writes.map(&:first)
    assert_equal "master", tap.writes.first.last[:base]
    assert_equal "clit-v1.1.0", tap.writes.first.last[:head]
    tap.writes.clear
    tap.current = "new"
    assert_match(/up to date/, tap.propose("v1.1.0", "new"))
    assert_empty tap.writes
  end

  def test_resume_after_creating_branch
    tap = FakeTap.new
    tap.branch_exists = true
    assert_equal "pr-url", tap.propose("v1.1.0", "new")
    assert_equal %w[contents/Formula/clit.rb pulls], tap.writes.map(&:first)
  end

  def test_refuse_downgrade_and_branch_conflict
    tap = FakeTap.new
    assert_match(/newer/, assert_raises(RuntimeError) { tap.propose("v1.0.0", "older") }.message)
    tap.branch_exists = true
    tap.pending = "someone else's changes"
    assert_match(/Unexpected formula/, assert_raises(RuntimeError) { tap.propose("v1.1.0", "new") }.message)
    tap.pending = "new"
    tap.extra_file = true
    assert_match(/Unexpected changes/, assert_raises(RuntimeError) { tap.propose("v1.1.0", "new") }.message)
    assert_empty tap.writes
  end
end

class FakeTap < Tap
  attr_accessor :current, :pending, :fail_pr, :branch_exists, :extra_file
  attr_reader :writes

  def initialize
    @current = "/releases/download/v1.0.1/"
    @writes = []
  end

  def api(path, method = "GET", **fields)
    writes << [path, fields] unless method == "GET"
    case "#{method} #{path}"
    when "GET git/ref/heads/master" then { "object" => { "sha" => "base" } }
    when "GET contents/Formula/clit.rb?ref=base" then { "sha" => "blob", "content" => Base64.encode64(current) }
    when "GET git/matching-refs/heads/clit-v1.1.0"
      branch_exists ? [{ "ref" => "refs/heads/clit-v1.1.0" }] : []
    when "GET compare/base...clit-v1.1.0"
      files = pending ? [{ "filename" => "Formula/clit.rb" }] : []
      files << { "filename" => "another-file" } if extra_file
      { "files" => files }
    when "GET contents/Formula/clit.rb?ref=clit-v1.1.0" then { "content" => Base64.encode64(pending) }
    when "POST git/refs" then self.branch_exists = true
    when "PUT contents/Formula/clit.rb" then self.pending = Base64.decode64(fields.fetch(:content))
    when "GET pulls?state=open&head=zeromask1337:clit-v1.1.0&base=master" then [@pr].compact
    when "POST pulls"
      raise IOError if fail_pr
      @pr = { "html_url" => "pr-url" }
    else raise "Unexpected #{method} #{path}"
    end
  end
end
