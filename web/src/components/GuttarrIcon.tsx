import { useId } from 'react';

interface GuttarrIconProps {
  className?: string;
}

export function GuttarrIcon({ className = 'h-8 w-8' }: GuttarrIconProps) {
  const gradientId = useId();

  return (
    <svg
      viewBox="0 0 512 512"
      fill="none"
      xmlns="http://www.w3.org/2000/svg"
      aria-hidden="true"
      className={className}
    >
      <defs>
        <linearGradient
          id={gradientId}
          x1="64"
          y1="32"
          x2="448"
          y2="480"
          gradientUnits="userSpaceOnUse"
        >
          <stop offset="0%" stopColor="#FBBF24" />
          <stop offset="55%" stopColor="#F59E0B" />
          <stop offset="100%" stopColor="#D97706" />
        </linearGradient>
      </defs>
      <rect x="16" y="16" width="480" height="480" rx="112" fill={`url(#${gradientId})`} />
      <rect
        x="22"
        y="22"
        width="468"
        height="468"
        rx="106"
        stroke="#FDE68A"
        strokeOpacity="0.35"
        strokeWidth="10"
      />
      <rect x="172" y="172" width="268" height="24" rx="8" fill="#FEF3C7" fillOpacity="0.28" />
      <rect x="72" y="72" width="368" height="76" rx="20" fill="#09090B" />
      <rect x="72" y="172" width="76" height="268" rx="20" fill="#09090B" />
      <rect x="232" y="218" width="208" height="76" rx="20" fill="#09090B" />
      <rect x="364" y="318" width="76" height="122" rx="20" fill="#09090B" />
      <rect x="172" y="364" width="168" height="76" rx="20" fill="#09090B" />
    </svg>
  );
}
