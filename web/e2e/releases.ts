import http from "node:http";
import type net from "node:net";

// A Releases server on 127.0.0.1 that answers like GitHub's "list releases"
// API, so no test asks GitHub (#390). Fh.start({ releasesURL }) points fh at
// it.
export class FakeReleases {
  // requests counts fh's checks.
  requests = 0;

  private constructor(
    private server: http.Server,
    readonly url: string,
  ) {}

  // start lists the releases with these tags. A tag with a hyphen is a
  // prerelease, as GitHub marks the ones GoReleaser publishes.
  static start(tags: string[]): Promise<FakeReleases> {
    return new Promise((resolve) => {
      const server = http.createServer((_req, res) => {
        fake.requests++;
        res.setHeader("Content-Type", "application/json");
        res.end(
          JSON.stringify(
            tags.map((tag) => ({ tag_name: tag, prerelease: tag.includes("-"), draft: false })),
          ),
        );
      });
      let fake: FakeReleases;
      server.listen(0, "127.0.0.1", () => {
        const { port } = server.address() as net.AddressInfo;
        fake = new FakeReleases(server, `http://127.0.0.1:${port}/releases`);
        resolve(fake);
      });
    });
  }

  stop(): Promise<void> {
    return new Promise((resolve) => this.server.close(() => resolve()));
  }
}
