import { defineComponent, type PublicProps } from "vue";

function collectProps<Target extends ComponentWithProps, Instance extends object>(
  this: CheckedSource<Instance, Target>,
  target: Target
): PropsFrom<Instance, Target>;
function collectProps<
  Target extends ComponentWithProps,
  Instance extends object,
  Fallback extends object | undefined,
>(
  this: CheckedSource<Instance, Target>,
  target: Target,
  fallback: CheckedSource<Fallback, Target>
): CollectedProps<Instance, Target, Fallback>;
function collectProps(this: object, target: ComponentWithProps, fallback?: object): object {
  const propOptions = "props" in target ? target.props : undefined;
  const propNames: unknown[] = Array.isArray(propOptions)
    ? propOptions
    : Object.keys(propOptions && typeof propOptions === "object" ? propOptions : {});

  const instance = this as Record<string, unknown>;
  const fallbackValues = fallback as Record<string, unknown> | undefined;
  const props: Record<string, unknown> = {};

  for (const name of propNames) {
    if (typeof name !== "string") continue;
    if (fallbackValues && name in fallbackValues) {
      props[name] = fallbackValues[name];
    }
    if (name in instance) {
      props[name] = instance[name];
    }
  }

  return props;
}

export default defineComponent({
  methods: { collectProps },
});

type ComponentWithProps = abstract new (...args: never[]) => { $props: object };

// Vue includes attributes such as key and ref in $props.
type TargetProps<Target extends ComponentWithProps> = Omit<
  InstanceType<Target>["$props"],
  keyof PublicProps
>;

type TargetPropNamesIn<Source, Target extends ComponentWithProps> = Source extends object
  ? Extract<keyof TargetProps<Target>, keyof Source>
  : never;

// Infer the source first, then check the types of its matching props.
type CheckedSource<Source, Target extends ComponentWithProps> = Source &
  NoInfer<Partial<Pick<TargetProps<Target>, TargetPropNamesIn<Source, Target>>> | undefined>;

type PropsFrom<Source, Target extends ComponentWithProps> = Source extends object
  ? Pick<Source, Extract<keyof Source, keyof TargetProps<Target>>>
  : never;

type CollectedProps<Instance, Target extends ComponentWithProps, Fallback> = Fallback extends object
  ? PropsWithFallback<PropsFrom<Instance, Target>, PropsFrom<Fallback, Target>>
  : PropsFrom<Instance, Target>;

type OptionalPropNames<Props> = {
  [Name in keyof Props]-?: Pick<Props, Name> extends Required<Pick<Props, Name>> ? never : Name;
}[keyof Props];
type RequiredPropNames<Props> = Exclude<keyof Props, OptionalPropNames<Props>>;

// Required instance props always win. Optional ones can take a value from the fallback.
type PropsWithFallback<InstanceProps, FallbackProps> = Omit<
  InstanceProps,
  OptionalPropNames<InstanceProps> & keyof FallbackProps
> & {
  [Name in keyof FallbackProps as Name extends RequiredPropNames<InstanceProps> ? never : Name]:
    | FallbackProps[Name]
    | (Name extends keyof InstanceProps ? InstanceProps[Name] : never);
};
