import { Footer } from "./parts/footer";
import { Header } from "./parts/header";
import { Autonomous } from "./sections/autonomous";
import { Boxes } from "./sections/boxes";
import { Control } from "./sections/control";
import { Direct } from "./sections/direct";
import { Faq } from "./sections/faq";
import { Hero } from "./sections/hero";
import { How } from "./sections/how";
import { Quickstart } from "./sections/quickstart";
import { Why } from "./sections/why";
import { copy } from "./copy";

/** The page: a skip link, the header, the hero and the eight sections, the footer. */
export function Page() {
  return (
    <>
      <a href="#main" className="sr-only focus:not-sr-only focus:fixed focus:left-4 focus:top-4 focus:z-20 focus:rounded-control focus:bg-surface focus:px-4 focus:py-2">
        {copy.skip}
      </a>
      <Header />
      <main id="main" tabIndex={-1}>
        <Hero />
        <How />
        <Autonomous />
        <Direct />
        <Boxes />
        <Why />
        <Control />
        <Quickstart />
        <Faq />
      </main>
      <Footer />
    </>
  );
}
