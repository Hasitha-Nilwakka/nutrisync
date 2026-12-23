// HowItWorksSection outlines the 4-step NutriSync user journey from onboarding and
// AI meal planning to daily macro/micronutrient tracking and evolving AI insights.
const STEPS = [
  {
    step: "01",
    title: "Profile & Nutrition Targets",
    description:
      "Confirm GDPR consent, record baseline biometrics, and pick from 16 diets, 12+ allergies, and AI-suggested calorie & macro targets.",
  },
  {
    step: "02",
    title: "Generate Meal Plans & Lists",
    description:
      "Build 5-step daily or weekly plans grounded in 560+ RAG recipes, swap meals or pick alternatives, and generate categorized grocery lists.",
  },
  {
    step: "03",
    title: "Track Macros & Micronutrients",
    description:
      "Log meals from your plan or manually, monitor daily calorie deficit/surplus trends, and review 9-nutrient RDA coverage.",
  },
  {
    step: "04",
    title: "Evolve with AI Insights",
    description:
      "Watch your 5-pillar Wellness Score update live while swaps, ratings, and feedback personalize future recommendations.",
  },
] as const

export function HowItWorksSection() {
  return (
    <section
      id="how-it-works"
      aria-labelledby="how-it-works-heading"
      className="border-t border-border/60 bg-muted/40"
    >
      <div className="mx-auto w-full max-w-7xl px-4 py-14 sm:px-6 sm:py-18 lg:px-8">
        <div className="mx-auto max-w-2xl text-center">
          <p className="text-xs font-semibold uppercase tracking-widest text-primary">
            Workflow
          </p>
          <h2
            id="how-it-works-heading"
            className="mt-2 text-2xl font-bold tracking-tight text-foreground sm:text-3xl"
          >
            From Baseline Biometrics to Daily Meal Clarity
          </h2>
        </div>

        <ol className="mt-10 grid grid-cols-1 gap-6 sm:grid-cols-2 lg:grid-cols-4">
          {STEPS.map((item) => (
            <li
              key={item.step}
              className="relative rounded-2xl border border-border/80 bg-card p-6 shadow-xs"
            >
              <span className="inline-flex rounded-lg bg-linear-to-r from-[#0B74B8] to-[#18A999] px-2.5 py-1 font-mono text-xs font-bold text-white">
                STEP {item.step}
              </span>
              <h3 className="mt-4 text-lg font-semibold text-foreground">
                {item.title}
              </h3>
              <p className="mt-2 text-sm leading-relaxed text-muted-foreground">
                {item.description}
              </p>
            </li>
          ))}
        </ol>
      </div>
    </section>
  )
}
