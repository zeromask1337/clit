# Render from local release assets. Only --propose may contact the tap.
require "base64"
require "digest"
require "json"
require "net/http"
require "openssl"
require "rubygems/version"

def verified_formula(tag, dir, installer: File.join(__dir__, "../install.sh"))
  raise "Expected a stable vX.Y.Z tag" unless tag.match?(/\Av(?:0|[1-9]\d*)(?:\.(?:0|[1-9]\d*)){2}\z/)

  manifest = File.binread(File.join(dir, "SHA256SUMS"))
  signature = File.binread(File.join(dir, "SHA256SUMS.sig"))
  pem = File.read(installer)[/^-----BEGIN PUBLIC KEY-----$.*?^-----END PUBLIC KEY-----$/m]
  key = OpenSSL::PKey::RSA.new(pem)
  unless signature.bytesize == 384 && key.verify("SHA256", signature, manifest)
    raise "SHA256SUMS signature verification failed"
  end

  # Reconstruct the exact sorted manifest, without trusting any paths in it.
  values = { version: tag.delete_prefix("v") }
  expected = %w[darwin_amd64 darwin_arm64 linux_amd64 linux_arm64].map do |target|
    name = "clit_#{tag}_#{target}.tar.gz"
    digest = Digest::SHA256.file(File.join(dir, name)).hexdigest
    values[target.to_sym] = digest
    "#{digest}  #{name}\n"
  end
  raise "Archives do not match signed SHA256SUMS for #{tag}" unless manifest == expected.join

  File.read(File.join(__dir__, "clit.rb.in")) % values
end

class Tap
  FORMULA_PATH = "Formula/clit.rb"

  def initialize(token)
    raise "Set HOMEBREW_TAP_TOKEN in the homebrew environment and retry Homebrew" if token.to_s.strip.empty?

    @http = Net::HTTP.new("api.github.com", 443)
    @http.use_ssl = true
    @headers = { "Authorization" => "Bearer #{token}", "User-Agent" => "clit-release",
                 "Content-Type" => "application/json" }
  end

  def api(path, method = "GET", **fields)
    body = JSON.generate(fields) unless fields.empty?
    response = @http.send_request(method, "/repos/zeromask1337/homebrew-tap/#{path}", body, @headers)
    raise "#{method} #{path}: #{response.code} #{response.message}" unless response.is_a?(Net::HTTPSuccess)

    JSON.parse(response.body)
  end

  def propose(tag, formula)
    branch = "clit-#{tag}"
    base = api("git/ref/heads/master").fetch("object").fetch("sha")
    current = api("contents/#{FORMULA_PATH}?ref=#{base}")
    installed = Base64.decode64(current.fetch("content"))
    return "Tap already up to date" if installed == formula

    previous = installed.scan(%r{/releases/download/v(\d+\.\d+\.\d+)/}).flatten.uniq
    unless previous.size == 1 && Gem::Version.new(previous.first) <= Gem::Version.new(tag.delete_prefix("v"))
      raise "Refusing to replace an unknown or newer tap version"
    end

    # Resume after a failed branch, commit or PR request without force-pushing.
    ref = "refs/heads/#{branch}"
    head = api("git/matching-refs/heads/#{branch}").find { |entry| entry["ref"] == ref }
    changes = head ? api("compare/#{base}...#{branch}").fetch("files") : []
    title = "clit #{tag}"
    if changes.empty?
      api("git/refs", "POST", ref: ref, sha: base) unless head
      api("contents/#{FORMULA_PATH}", "PUT", branch: branch, sha: current.fetch("sha"), message: title,
          content: Base64.strict_encode64(formula))
    else
      raise "Unexpected changes on #{branch}" unless changes.map { |file| file["filename"] } == [FORMULA_PATH]

      pending = api("contents/#{FORMULA_PATH}?ref=#{branch}")
      raise "Unexpected formula on #{branch}" unless Base64.decode64(pending.fetch("content")) == formula
    end

    pr = api("pulls?state=open&head=zeromask1337:#{branch}&base=master").first
    pr ||= api("pulls", "POST", title: title, head: branch, base: "master",
               body: "Verified all four archives against the signed checksums for " \
                     "https://github.com/zeromask1337/clit/releases/tag/#{tag}.")
    pr.fetch("html_url")
  end
end

if $PROGRAM_NAME == __FILE__
  tag, dir, mode = ARGV
  unless ARGV.length == 2 || (ARGV.length == 3 && mode == "--propose")
    abort "Usage: ruby scripts/homebrew.rb TAG ASSETS_DIR [--propose]"
  end
  tap = Tap.new(ENV["HOMEBREW_TAP_TOKEN"]) if mode
  formula = verified_formula(tag, dir)
  puts(tap ? tap.propose(tag, formula) : formula)
end
