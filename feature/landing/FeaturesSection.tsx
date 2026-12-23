// FeaturesSection presents the six core NutriSync capabilities across Part 1 wellness analytics
// and Part 2 AI meal planning, RAG recipe intelligence, function-calling nutrition, and privacy.
import {
  BarChart3,
  BookOpen,
  BrainCircuit,
  CalendarDays,
  Calculator,
  ShieldAlert,
} from "lucide-react"

const FEATURES = [
  {
    id: "meal-planner",
    icon: CalendarDays,
    badge: "5-Step Sequential AI",
    title: "Personalized Daily & Weekly Meal Plans",
    description:
      "Chained 5-step prompting builds structured meal plans with allergen-safe alternatives, cross-day meal swaps, immutable version restore, and categorized 8-group grocery lists.",
    accentClass: "text-[#0B74B8] dark:text-[#38BDF8] bg-[#0B74B8]/10",
  },
  {
    id: "rag-cookbook",
    icon: BookOpen,
    badge: "pgvector + fastembed",
    title: "RAG Smart Cookbook & AI Recipe Chef",
    description:
      "Search 560+ recipes and 666 ingredients semantically or by macros, allergies, and micronutrients. Generate custom recipes, swap pantry ingredients, and rate community dishes.",
    accentClass: "text-[#18A999] dark:text-[#22B8B0] bg-[#18A999]/10",
  },
  {
    id: "function-calling",
    icon: Calculator,
    badge: "Authoritative Math",
    title: "Function-Calling Macros & Micronutrients",
    description:
      "Every portion adjustment, substitution, and logged meal computes exact calories, macros, 9 micronutrients vs. RDA, deficiency food suggestions, and enhanced sustainability metrics.",
    accentClass: "text-[#43B047] dark:text-[#5AC155] bg-[#43B047]/10",
  },
  {
    id: "wellness-engine",
    icon: BarChart3,
    badge: "Vectorized Analytics",
    title: "5-Pillar Wellness Score & Deficit Trends",
    description:
      "Every check-in updates a transparent 0–100 score across BMI (25%), Activity (25%), Nutrition (20%), Progress (15%), and Habits (15%) alongside 7d/30d calorie deficit charts.",
    accentClass: "text-[#0B74B8] dark:text-[#38BDF8] bg-[#0B74B8]/10",
  },
  {
    id: "ai-guardrails",
    icon: BrainCircuit,
    badge: "3-Layer Guardrails",
    title: "Allergen-Safe AI & Preference Learning",
    description:
      "Supports 16 diets plus 12 canonical and custom allergies. Fail-closed Layer 3 guardrails block contraindicated foods while preference history personalizes future plans.",
    accentClass: "text-[#18A999] dark:text-[#22B8B0] bg-[#18A999]/10",
  },
  {
    id: "privacy",
    icon: ShieldAlert,
    badge: "Privacy & Security",
    title: "Encrypted PII, OAuth, 2FA & GDPR",
    description:
      "Health PII is encrypted at rest with AES-256-GCM, direct identifiers are stripped before any LLM call, accounts support OAuth2 & TOTP 2FA, and full GDPR JSON export is one click away.",
    accentClass: "text-[#43B047] dark:text-[#5AC155] bg-[#43B047]/10",
  },
] as const

export function FeaturesSection() {
  return (
    <section
      id="features"
      aria-labelledby="features-heading"
      className="mx-auto w-full max-w-7xl px-4 py-14 sm:px-6 sm:py-18 lg:px-8"
    >
      <div className="mx-auto max-w-2xl text-center">
        <p className="text-xs font-semibold uppercase tracking-widest text-primary">
          Platform Capabilities
        </p>
        <h2
          id="features-heading"
          className="mt-2 text-2xl font-bold tracking-tight text-foreground sm:text-3xl"
        >
          End-to-End AI Nutrition &amp; Biometric Intelligence
        </h2>
        <p className="mt-3 text-sm leading-relaxed text-muted-foreground sm:text-base">
          From RAG-grounded meal planning and categorized grocery lists to live
          micronutrient analysis and deterministic wellness scoring—with zero black-box math.
        </p>
      </div>

      <div className="mt-10 grid grid-cols-1 gap-6 md:grid-cols-2 lg:grid-cols-3">
        {FEATURES.map((feature) => {
          const Icon = feature.icon
          return (
            <article
              key={feature.id}
              id={feature.id === "privacy" ? "privacy" : undefined}
              className="flex flex-col justify-between rounded-2xl border border-border/80 bg-card p-6 shadow-xs transition-shadow hover:shadow-md"
            >
              <div>
                <div className="flex items-center justify-between gap-3">
                  <span
                    className={`inline-flex size-10 items-center justify-center rounded-xl ${feature.accentClass}`}
                  >
                    <Icon className="size-5" aria-hidden="true" />
                  </span>
                  <span className="rounded-full bg-secondary px-2.5 py-0.5 text-xs font-medium text-secondary-foreground">
                    {feature.badge}
                  </span>
                </div>
                <h3 className="mt-5 text-lg font-semibold text-foreground">
                  {feature.title}
                </h3>
                <p className="mt-2 text-sm leading-relaxed text-muted-foreground">
                  {feature.description}
                </p>
              </div>
            </article>
          )
        })}
      </div>
    </section>
  )
}
